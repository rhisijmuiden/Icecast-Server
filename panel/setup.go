package main

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/rhisijmuiden/icecast-server/panel/internal/icecast"
	"github.com/rhisijmuiden/icecast-server/panel/internal/iceconf"
	"github.com/rhisijmuiden/icecast-server/panel/internal/server"
)

const adminPasswordEnv = "ICECAST_ADMIN_PASSWORD"

// randomPassword gives about 119 bits, without characters that look alike.
func randomPassword() string {
	const chars = "abcdefghjkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789" // 55
	buf := make([]byte, 0, 24)
	for one := make([]byte, 1); len(buf) < 24; {
		rand.Read(one)
		if int(one[0]) < 256/len(chars)*len(chars) { // no modulo bias
			buf = append(buf, chars[int(one[0])%len(chars)])
		}
	}
	return string(buf[:6]) + "-" + string(buf[6:12]) + "-" + string(buf[12:18]) + "-" + string(buf[18:])
}

// initConfig makes the first icecast.xml. An existing file is never touched.
func initConfig(args []string, out io.Writer) error {
	fl := flag.NewFlagSet("init", flag.ExitOnError)
	path := fl.String("config", defaultConfig, "file to create")
	template := fl.String("template", "", "icecast.xml to start from (default: built in)")
	hostname := fl.String("hostname", "", "public name of the server")
	password := fl.String("admin-password", "", "admin password; "+adminPasswordEnv+" is safer, arguments are visible to other users")
	imported := fl.String("import", "", "take over an existing icecast.xml")
	fl.Parse(args)

	if _, err := os.Lstat(*path); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	data := defaultTemplate
	if *template != "" {
		var err error
		if data, err = os.ReadFile(*template); err != nil {
			return err
		}
	}
	conf, err := iceconf.Parse(data)
	if err != nil {
		return fmt.Errorf("template: %w", err)
	}
	if *imported != "" {
		old, err := os.ReadFile(*imported)
		if err != nil {
			return err
		}
		tpl := conf
		if conf, err = iceconf.Parse(old); err != nil {
			return fmt.Errorf("%s: %w", *imported, err)
		}
		conf.AdoptPaths(tpl)
	}
	if *hostname == "" && *imported == "" {
		*hostname, _ = os.Hostname()
	}
	if *hostname != "" {
		s := conf.Settings()
		s.Hostname = *hostname
		conf.SetSettings(s)
	}

	if *password == "" {
		*password = os.Getenv(adminPasswordEnv)
	}
	generated := ""
	switch {
	case server.ValidPassword(*password):
		conf.SetPassword(iceconf.Admin, *password)
	case *imported != "" && *password == "" && conf.Password(iceconf.Admin) != "":
		// Keep the password of the imported file.
	default:
		generated = randomPassword()
		conf.SetPassword(iceconf.Admin, generated)
	}
	if *imported == "" {
		conf.SetPassword(iceconf.Source, randomPassword())
		conf.SetPassword(iceconf.Relay, randomPassword())
	}
	if data, err = conf.Bytes(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(*path), 0o750); err != nil {
		return err
	}
	if err := iceconf.WriteAtomic(*path, data, 0o640, false); err != nil {
		return err
	}
	if generated != "" {
		fmt.Fprintln(out, "admin-password: "+generated)
	}
	return nil
}

// resetPassword is the way back in for someone with root on the server.
func resetPassword(args []string, out io.Writer) error {
	fl := flag.NewFlagSet("reset-password", flag.ExitOnError)
	path := fl.String("config", defaultConfig, "icecast.xml")
	stateDir := fl.String("state", defaultState, "directory of the panel")
	fl.Parse(args)

	if err := becomeOwner(*path); err != nil {
		return err
	}
	password := randomPassword()
	file := iceconf.NewFile(*path, filepath.Join(*stateDir, "backups"))
	before, after, err := file.Update("password-admin", func(c *iceconf.Config) (*iceconf.Config, error) {
		c.SetPassword(iceconf.Admin, password)
		return c, nil
	})
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "admin-user: "+after.AdminUser())
	fmt.Fprintln(out, "admin-password: "+password)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err := icecast.New(file).Reload(ctx, icecast.EndpointOf(before), icecast.EndpointOf(after)); err != nil {
		fmt.Fprintln(os.Stderr, "Saved, but Icecast did not confirm it. Restart Icecast: systemctl restart "+strings.TrimSuffix(iceService, ".service"))
	}
	return nil
}

// becomeOwner drops root to the user that owns the configuration. The panel
// can write to these directories, so root should not work in them.
func becomeOwner(path string) error {
	if os.Geteuid() != 0 {
		return nil
	}
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", path)
	}
	owner := st.Sys().(*syscall.Stat_t)
	if owner.Uid == 0 {
		return nil
	}
	if err := syscall.Setgroups([]int{int(owner.Gid)}); err != nil {
		return err
	}
	if err := syscall.Setgid(int(owner.Gid)); err != nil {
		return err
	}
	return syscall.Setuid(int(owner.Uid))
}
