package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Helper is the root side: started by systemd for one request, then it ends.
type Helper struct {
	StateDir string // of the panel, not trusted
	Dir      string // our own, root only writable
	Service  string // Icecast unit
	GitHub   *GitHub
	Platform Platform
	// Run executes a command and returns its output; replaced in tests.
	Run func(ctx context.Context, log io.Writer, env []string, name string, args ...string) (string, error)
}

// codeError carries the code the frontend translates.
type codeError struct {
	code string
	err  error
}

func (e codeError) Error() string { return e.code + ": " + e.err.Error() }

// RunCommand is the real Run.
func RunCommand(ctx context.Context, log io.Writer, env []string, name string, args ...string) (string, error) {
	var out strings.Builder
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append([]string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C.UTF-8", "HOME=/root"}, env...)
	cmd.Stdout = io.MultiWriter(&out, log)
	cmd.Stderr = log
	fmt.Fprintf(log, "\n# %s %s\n", name, strings.Join(args, " "))
	err := cmd.Run()
	return strings.TrimSpace(out.String()), err
}

// Handle carries out the waiting request.
func (h *Helper) Handle(ctx context.Context) error {
	if err := os.MkdirAll(h.Dir, 0o755); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(h.Dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("another helper is running")
	}
	req, err := takeRequest(h.StateDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	logFile, err := os.OpenFile(filepath.Join(h.Dir, "helper.log"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer logFile.Close()

	st := Status{Action: req.Action, State: "running"}
	if err := writeStatus(h.Dir, st); err != nil {
		return err
	}
	if req.Action == "restart" {
		if _, err = h.Run(ctx, logFile, nil, "systemctl", "restart", h.Service); err != nil {
			err = codeError{"restart_failed", err}
		}
	} else {
		st.Version, err = h.update(ctx, logFile, req.Channel)
	}
	st.State = "done"
	if err != nil {
		slog.Error("request failed", "action", req.Action, "err", err)
		fmt.Fprintln(logFile, err)
		st.State, st.ErrorCode = "failed", "internal"
		if ce, ok := errors.AsType[codeError](err); ok {
			st.ErrorCode = ce.code
		}
	}
	return writeStatus(h.Dir, st)
}

// update looks everything up itself: the request only chose the channel.
func (h *Helper) update(ctx context.Context, log io.Writer, channel string) (string, error) {
	current, err := h.Run(ctx, log, nil, "dpkg-query", "-W", "-f", "${Version}", Package)
	if err != nil {
		return "", codeError{"not_installed", err}
	}
	lookup, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	rel, err := h.GitHub.Latest(lookup, channel, h.Platform)
	if errors.Is(err, ErrNoRelease) {
		return "", codeError{"no_update", err}
	}
	if err != nil {
		return "", codeError{"check_failed", err}
	}
	if rel.Asset == nil {
		return "", codeError{"unsupported", errors.New("no package for this system")}
	}
	ok, downgrade := Allowed(current, rel.Version, channel)
	if !ok {
		return "", codeError{"no_update", fmt.Errorf("%s does not replace %s", rel.Version, current)}
	}

	dir := filepath.Join(h.Dir, "download")
	if err := os.RemoveAll(dir); err != nil {
		return "", err
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	deb := filepath.Join(dir, rel.Asset.File) // the name was checked against validFile
	if err := h.download(ctx, rel, deb); err != nil {
		return "", err
	}
	for field, want := range map[string]string{"Package": Package, "Version": rel.Version} {
		got, err := h.Run(ctx, log, nil, "dpkg-deb", "-f", deb, field)
		if err != nil || got != want {
			return "", codeError{"verify_failed", fmt.Errorf("package field %s is %q, expected %q", field, got, want)}
		}
	}
	args := []string{"install", "-y", "-o", "Dpkg::Options::=--force-confold", "-o", "DPkg::Lock::Timeout=300"}
	if downgrade {
		args = append(args, "--allow-downgrades")
	}
	// No deadline here: killing dpkg halfway leaves a broken system.
	if _, err := h.Run(context.WithoutCancel(ctx), log, []string{"DEBIAN_FRONTEND=noninteractive"}, "apt-get", append(args, deb)...); err != nil {
		return "", codeError{"install_failed", err}
	}
	return rel.Version, nil
}

func (h *Helper) download(ctx context.Context, rel *Release, path string) error {
	body, err := h.GitHub.open(ctx, rel.downloadURL)
	if err != nil {
		return codeError{"download_failed", err}
	}
	defer body.Close()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, sum), io.LimitReader(body, rel.Asset.Size+1))
	if err != nil {
		return codeError{"download_failed", err}
	}
	if err := f.Sync(); err != nil {
		return err
	}
	got := hex.EncodeToString(sum.Sum(nil))
	if n != rel.Asset.Size || got != rel.Asset.SHA256 {
		return codeError{"verify_failed", errors.New("size or sha256 differs from the manifest")}
	}
	if rel.digest != "" && rel.digest != "sha256:"+got {
		return codeError{"verify_failed", errors.New("sha256 differs from the GitHub digest")}
	}
	return nil
}
