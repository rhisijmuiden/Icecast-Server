// Command icecast-panel is the admin panel of the Icecast server.
package main

import (
	"context"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/rhisijmuiden/icecast-server/panel/internal/collector"
	"github.com/rhisijmuiden/icecast-server/panel/internal/icecast"
	"github.com/rhisijmuiden/icecast-server/panel/internal/iceconf"
	"github.com/rhisijmuiden/icecast-server/panel/internal/mailer"
	"github.com/rhisijmuiden/icecast-server/panel/internal/server"
	"github.com/rhisijmuiden/icecast-server/panel/internal/state"
	"github.com/rhisijmuiden/icecast-server/panel/internal/store"
	"github.com/rhisijmuiden/icecast-server/panel/internal/update"
)

// version is set with -ldflags "-X main.version=1.0.0".
var version = "dev"

const (
	defaultConfig = "/etc/icecast-server/icecast.xml"
	defaultState  = "/var/lib/icecast-panel"
	defaultHelper = "/var/lib/icecast-panel-helper"
	iceService    = "icecast-server.service"
	updateBaseEnv = "ICECAST_PANEL_UPDATE_BASE" // only for tests
)

func main() {
	cmd, args := "serve", os.Args[1:]
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		cmd, args = args[0], args[1:]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve(args)
	case "helper":
		err = helper(args)
	case "init":
		err = initConfig(args, os.Stdout)
	case "reset-password":
		err = resetPassword(args, os.Stdout)
	case "version":
		fmt.Println(version)
	default:
		fmt.Fprintln(os.Stderr, "usage: icecast-panel [serve | init | reset-password | helper | version] [flags]")
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "icecast-panel "+cmd+":", err)
		os.Exit(1)
	}
}

func env(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func serve(args []string) error {
	fl := flag.NewFlagSet("serve", flag.ExitOnError)
	config := fl.String("config", defaultConfig, "icecast.xml")
	stateDir := fl.String("state", defaultState, "directory for the panel's own data")
	helperDir := fl.String("helper-state", defaultHelper, "directory where the root helper writes its status")
	listen := fl.String("listen", env("ICECAST_PANEL_LISTEN", ":8008"), "address to listen on")
	tlsMode := fl.String("tls", env("ICECAST_PANEL_TLS", "auto"), `"auto" (self-signed), "off" or "cert.pem,key.pem"`)
	trustEnv, _ := strconv.ParseBool(env("ICECAST_PANEL_TRUST_PROXY", "false"))
	trust := fl.Bool("trust-proxy", trustEnv, "take the client address from X-Forwarded-For")
	webDir := fl.String("web-dir", "", "development: serve the frontend from this directory")
	fl.Parse(args)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := os.MkdirAll(*stateDir, 0o700); err != nil {
		return err
	}
	file := iceconf.NewFile(*config, filepath.Join(*stateDir, "backups"))
	conf, err := file.Load()
	if err != nil {
		return fmt.Errorf("%s: %w", *config, err)
	}
	st, err := state.Open(*stateDir)
	if err != nil {
		return err
	}
	db, err := store.Open(filepath.Join(*stateDir, "history.db"))
	if err != nil {
		return err
	}
	defer db.Close()

	host := func() string {
		if c, err := file.Load(); err == nil {
			return c.Hostname()
		}
		return "icecast"
	}
	ice := icecast.New(file)
	mail := &mailer.Mailer{State: st, Queue: db, Host: host}
	coll := &collector.Collector{Icecast: ice, File: file, Store: db, State: st, Mailer: mail, Interval: 30 * time.Second}
	updates := &update.Checker{Current: version, StateDir: *stateDir, HelperDir: *helperDir,
		GitHub: update.NewGitHub(os.Getenv(updateBaseEnv)), Platform: update.CurrentPlatform(),
		Channel: func() string { return st.Get().Channel }}
	updates.Load()

	l, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	srv := &server.Server{Version: version, StateDir: *stateDir, TrustProxy: *trust, Port: l.Addr().(*net.TCPAddr).Port,
		File: file, State: st, Icecast: ice, Store: db, Mailer: mail, Collector: coll, Updates: updates}
	updates.OnAvailable = srv.OnUpdate

	var web fs.FS = webRoot()
	if *webDir != "" {
		web = os.DirFS(*webDir)
	}
	handler := srv.Handler(web, *webDir != "")
	var jobs sync.WaitGroup
	defer func() { // before the database closes: a mail that was just sent must leave the queue
		stop()
		jobs.Wait()
	}()
	jobs.Go(func() { coll.Run(ctx) })
	jobs.Go(func() { mail.Run(ctx) })
	go updates.Run(ctx)
	slog.Info("panel started", "version", version, "listen", l.Addr().String(), "tls", *tlsMode != "off")
	return server.Serve(ctx, l, handler, *tlsMode, *stateDir, conf.Hostname())
}

// helper is started as root by systemd, see internal/update/helper.go.
func helper(args []string) error {
	fl := flag.NewFlagSet("helper", flag.ExitOnError)
	stateDir := fl.String("state", defaultState, "directory of the panel")
	dir := fl.String("helper-state", defaultHelper, "own directory, only writable by root")
	service := fl.String("service", iceService, "systemd unit of Icecast")
	fl.Parse(args)
	h := &update.Helper{StateDir: *stateDir, Dir: *dir, Service: *service,
		GitHub: update.NewGitHub(os.Getenv(updateBaseEnv)), Platform: update.CurrentPlatform(), Run: update.RunCommand}
	return h.Handle(context.Background())
}
