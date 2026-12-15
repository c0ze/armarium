// Package server opens Armarium from a config and runs it: the command line
// and the desktop app both start the server through here.
package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/c0ze/armarium/internal/auth"
	"github.com/c0ze/armarium/internal/config"
	"github.com/c0ze/armarium/internal/covers"
	"github.com/c0ze/armarium/internal/formats"
	"github.com/c0ze/armarium/internal/httpapi"
	"github.com/c0ze/armarium/internal/scan"
	"github.com/c0ze/armarium/internal/store"
)

// App is everything a command needs, opened from the config.
type App struct {
	Cfg     config.Config
	Store   *store.Store
	Scanner *scan.Scanner
	Log     *slog.Logger
	Version string
}

// ServeOptions are what the caller adds to a running server.
type ServeOptions struct {
	UI   fs.FS        // built web app; nil serves no UI
	Host httpapi.Host // the desktop app; nil from the command line
	// Ready is called once the server listens, with its address.
	Ready func(addr string)
	// OnSetup is called with the first-run setup link while no owner
	// password exists; the desktop app opens it in the browser.
	OnSetup func(url string)
	// Listener, when set, is used instead of listening on Cfg.Listen: the
	// desktop app takes the port before it changes the database.
	Listener net.Listener
}

// Open opens the data folder and database for cfg. syncLibraries makes every
// configured library exist and refuses a library the database holds but the
// config no longer names; `armarium library` skips it to repair exactly that.
func Open(cfg config.Config, log *slog.Logger, syncLibraries bool) (*App, error) {
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return nil, err
	}
	st, err := store.Open(filepath.Join(cfg.DataDir, "armarium.db"))
	if err != nil {
		return nil, err
	}
	libs := make([]store.Library, len(cfg.Libraries))
	for i, l := range cfg.Libraries {
		libs[i] = store.Library{Name: l.Name, Root: l.Root, Kind: l.Kind}
	}
	if syncLibraries {
		if err := st.SyncLibraries(context.Background(), libs); err != nil {
			st.Close()
			var unconfigured *store.UnconfiguredError
			if errors.As(err, &unconfigured) {
				name := strconv.Quote(unconfigured.Names[0])
				return nil, fmt.Errorf("%w. Put it back in the config, rename it with `armarium library rename %s NEW`, or delete it and its reading progress with `armarium library rm %s`", err, name, name)
			}
			return nil, err
		}
	}
	sc := &scan.Scanner{
		Store: st, Libraries: cfg.Libraries, Workers: cfg.Scan.Workers, Log: log,
		DirSleep: time.Duration(cfg.Scan.DirSleepMS) * time.Millisecond,
		Limits:   formats.Limits{MaxEntryBytes: cfg.Limits.MaxEntryBytes, MaxEntries: cfg.Limits.MaxEntries},
	}
	return &App{Cfg: cfg, Store: st, Scanner: sc, Log: log}, nil
}

// Close closes the database, checkpointing the WAL.
func (a *App) Close() error { return a.Store.Close() }

// Serve runs the HTTP server until ctx is cancelled.
func (a *App) Serve(ctx context.Context, opts ServeOptions) error {
	cv := &covers.Service{
		Dir:       filepath.Join(a.Cfg.DataDir, "covers"),
		MaxPixels: a.Cfg.Limits.MaxImagePixels,
		MaxBytes:  a.Cfg.Limits.MaxEntryBytes,
	}
	hash, err := a.PasswordHash(ctx)
	if err != nil {
		return err
	}
	if cleared, err := a.Store.ResetSessionsIfPasswordChanged(ctx, hash); err != nil {
		return err
	} else if cleared {
		a.Log.Info("owner sessions cleared: the password changed")
	}
	// Page numbers stored before the root-first order move to the new numbers
	// before anything is served; a comic that cannot be opened now is retried at
	// the next start or scan. A database error stops the start: serving would
	// resume the comics not yet renumbered on the wrong image.
	if err := a.Scanner.RemapPageOrder(ctx); err != nil {
		return fmt.Errorf("page order remap: %w", err)
	}
	srv := httpapi.New(a.Cfg, a.Store, a.Scanner, cv, opts.UI, a.Log)
	defer srv.Close()
	srv.Host = opts.Host
	if hash == "" {
		srv.SetupCode = httpapi.NewSetupCode()
	}
	ln := opts.Listener
	if ln == nil {
		if ln, err = net.Listen("tcp", a.Cfg.Listen); err != nil {
			return err
		}
	}
	schedCtx, stopSched := context.WithCancel(ctx)
	var schedDone chan struct{}
	if h := a.Cfg.Scan.IntervalH; h > 0 {
		schedDone = make(chan struct{})
		go func() {
			defer close(schedDone)
			a.scheduledScans(schedCtx, time.Duration(h)*time.Hour)
		}()
	}
	a.Log.Info("armarium listening", "version", a.Version, "addr", ln.Addr().String(), "libraries", len(a.Cfg.Libraries))
	if opts.Ready != nil {
		opts.Ready(ln.Addr().String())
	}
	if srv.SetupCode != "" {
		url := baseURL(ln.Addr().String()) + "/setup#code=" + srv.SetupCode
		a.Log.Info("Finish setup: " + url)
		if host, _, _ := net.SplitHostPort(ln.Addr().String()); !net.ParseIP(host).IsLoopback() {
			a.Log.Info("From another computer, use this server's address instead of 127.0.0.1 in the setup link")
		}
		if opts.OnSetup != nil {
			opts.OnSetup(url)
		}
	}
	err = srv.ServeListener(ctx, ln)
	stopSched()
	if schedDone != nil {
		<-schedDone
	}
	a.Scanner.Close()
	return err
}

// baseURL is where a browser on this machine reaches a server listening on
// addr: 127.0.0.1 for loopback and every-interface addresses.
func baseURL(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://" + addr
	}
	if ip := net.ParseIP(host); host == "" || ip == nil || ip.IsUnspecified() || ip.IsLoopback() {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

// PasswordHash is the owner password in force: password_hash from the config,
// else the one stored in the database. "" means none is set yet.
func (a *App) PasswordHash(ctx context.Context) (string, error) {
	if a.Cfg.PasswordHash != "" {
		return a.Cfg.PasswordHash, nil
	}
	return a.Store.OwnerPassword(ctx)
}

// SetPassword stores a new owner password (at least 8 characters) and ends
// every owner session. A password_hash in the config would hide it, so that
// is refused.
func (a *App) SetPassword(ctx context.Context, password string) error {
	if a.Cfg.PasswordHash != "" {
		return errors.New("password_hash in the config wins over a stored password; remove it from armarium.toml first")
	}
	if len(password) < 8 {
		return errors.New("use at least 8 characters")
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	return a.Store.SetOwnerPassword(ctx, hash)
}

// scheduledScans is off by default: scans cost NAS I/O, so they are opt-in.
func (a *App) scheduledScans(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := a.Scanner.Start(ctx, ""); err != nil && !errors.Is(err, scan.ErrRunning) && !errors.Is(err, context.Canceled) {
				a.Log.Error("scheduled scan", "err", err)
			}
		}
	}
}
