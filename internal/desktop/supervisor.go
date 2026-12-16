package desktop

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/c0ze/armarium/internal/config"
	"github.com/c0ze/armarium/internal/httpapi"
	"github.com/c0ze/armarium/internal/server"
	"github.com/c0ze/armarium/internal/store"
	"github.com/c0ze/armarium/internal/tailscale"
)

// LoginItem starts Armarium when the user logs in.
type LoginItem interface {
	Enabled() bool
	SetEnabled(on bool) error
}

// State is what the tray shows.
type State struct {
	Running  bool
	URL      string // where this computer's browser reaches Armarium
	SetupURL string // the first-run setup link, while no password exists
	Err      string // why Armarium stopped, or why the last change was undone
}

// Supervisor runs the server on the managed config and restarts it when
// Settings change. It is the httpapi.Host of the server it runs.
type Supervisor struct {
	Paths       Paths
	Log         *slog.Logger
	UI          fs.FS
	Version     string
	DefaultPort int // 0 means config.DefaultPort
	OnState     func(State)
	LoginItem   LoginItem // nil where the platform has none

	beforeReload func() // test hook: runs just before a restart

	applyMu     sync.Mutex // one Apply at a time: they share the .new file and the restart
	mu          sync.Mutex
	app         *server.App
	cancelServe context.CancelFunc
	state       State
	previous    []byte // the config before the last Apply, put back if the new one won't start
	carriedErr  string // shown with the next running state
	scanNext    bool   // scan once the restarted server is up (a library was added or moved)
	tsErr       string // why tailscale serve couldn't be set up
	pending     *pending
	sessionsEnd bool   // the owner sessions of earlier runs of the app were ended
	lastFolder  string // the folder last chosen in the folder dialog
}

// pending is what the restart after an Apply does once it has the port, so a
// start that fails leaves the database and Tailscale as the old config had them.
type pending struct {
	renames     map[string]string
	removals    []string
	tsOff, tsOn bool
	tsOldPort   int
}

// Run serves until ctx is cancelled. The first run writes a managed config
// for this computer only, with no libraries; setup fills it in.
func (s *Supervisor) Run(ctx context.Context) error {
	if err := os.MkdirAll(filepath.Dir(s.Paths.Config), 0o700); err != nil {
		return err
	}
	if _, err := os.Stat(s.Paths.Config); errors.Is(err, fs.ErrNotExist) {
		port := s.DefaultPort
		if port == 0 {
			port = config.DefaultPort
		}
		if err := config.WriteManaged(s.Paths.Config, config.Settings{Network: "local", Port: port}, s.Paths.Data, ""); err != nil {
			return err
		}
	}
	for ctx.Err() == nil {
		started, err := s.runOnce(ctx)
		if ctx.Err() != nil {
			break
		}
		if err == nil {
			continue // a requested restart
		}
		msg := friendly(err)
		s.Log.Error("armarium stopped", "err", err)
		s.mu.Lock()
		prev := s.previous
		s.previous = nil
		s.mu.Unlock()
		if prev != nil && !started {
			// The new settings don't start: put the old ones back and say why.
			if werr := os.WriteFile(s.Paths.Config, prev, 0o600); werr == nil {
				s.mu.Lock()
				s.carriedErr = "Your last change was undone: " + msg
				s.pending = nil
				s.mu.Unlock()
				continue
			}
		}
		s.setState(State{Err: msg})
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
		}
	}
	return nil
}

// runOnce opens and serves the current config until a restart or ctx ends.
func (s *Supervisor) runOnce(ctx context.Context) (started bool, err error) {
	cfg, err := config.Load(s.Paths.Config)
	if err != nil {
		return false, err
	}
	// Take the port before the database changes: a start that can't listen
	// must leave the database as the old config expects it.
	ln, err := server.Listen(cfg.Listen)
	if err != nil {
		return false, err
	}
	defer ln.Close()
	s.mu.Lock()
	p := s.pending
	s.mu.Unlock()
	app, err := server.Open(cfg, s.Log, p == nil)
	if err == nil && p != nil {
		if err = app.Store.ChangeLibraries(ctx, p.renames, p.removals, storeLibraries(cfg), false); err != nil {
			app.Close()
		}
	}
	if err != nil {
		return false, err
	}
	// The database matches the new config now: keep it, even if serving fails.
	s.mu.Lock()
	s.previous, s.pending = nil, nil
	endSessions := !s.sessionsEnd
	s.mu.Unlock()
	// A browser session lasts as long as the app: the first start of each run
	// ends the sessions an earlier run left (REPLY-31 §10). The restarts after
	// a Settings save are in this run and keep them, and the command-line and
	// Docker server keep theirs across restarts.
	if endSessions {
		if n, err := app.Store.EndSessions(ctx); err != nil {
			s.Log.Warn("end browser sessions of the last run", "err", err)
		} else {
			s.mu.Lock()
			s.sessionsEnd = true
			s.mu.Unlock()
			if n > 0 {
				s.Log.Info("browser sessions of the last run ended", "sessions", n)
			}
		}
	}
	app.Version = s.Version
	serveCtx, cancel := context.WithCancel(ctx)
	s.mu.Lock()
	s.app, s.cancelServe = app, cancel
	s.mu.Unlock()
	url := "http://127.0.0.1:" + strconv.Itoa(port(cfg))
	err = app.Serve(serveCtx, server.ServeOptions{
		UI:       s.UI,
		Host:     s,
		Listener: ln,
		Ready: func(string) {
			started = true
			s.mu.Lock()
			msg, scan := s.carriedErr, s.scanNext
			s.carriedErr, s.scanNext = "", false
			s.mu.Unlock()
			s.setState(State{Running: true, URL: url, Err: msg})
			if p != nil {
				go s.updateTailscale(serveCtx, p.tsOff, p.tsOn, p.tsOldPort, port(cfg))
			}
			if scan {
				// Start, not Run: the server waits for this scan when it stops,
				// so the database is never closed under it.
				if err := app.Scanner.Start(serveCtx, ""); err != nil && serveCtx.Err() == nil {
					s.Log.Warn("scan after settings change", "err", err)
				}
			}
		},
		OnSetup: func(link string) {
			s.mu.Lock()
			st := s.state
			s.mu.Unlock()
			st.SetupURL = link
			s.setState(st)
		},
	})
	cancel()
	app.Close()
	s.mu.Lock()
	s.app, s.cancelServe = nil, nil
	s.mu.Unlock()
	s.setState(State{})
	return started, err
}

func (s *Supervisor) setState(st State) {
	s.mu.Lock()
	s.state = st
	s.mu.Unlock()
	if s.OnState != nil {
		s.OnState(st)
	}
}

// State is the latest state.
func (s *Supervisor) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

// Scanning reports a running library scan.
func (s *Supervisor) Scanning() bool {
	if a := s.current(); a != nil {
		return a.Scanner.Status().Running
	}
	return false
}

func (s *Supervisor) current() *server.App {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.app
}

func port(c config.Config) int {
	if c.Desktop != nil && c.Desktop.Port != 0 {
		return c.Desktop.Port
	}
	return config.DefaultPort
}

// librariesGrew reports a library folder in next that old didn't have. A
// removed library's folder doesn't count: added back in the same save, it is
// a new, empty library.
func librariesGrew(old, next []config.Library, removals []string) bool {
	for _, n := range next {
		found := false
		for _, o := range old {
			if o.Root == n.Root && o.Kind == n.Kind && o.Calibre == n.Calibre && !slices.Contains(removals, o.Name) {
				found = true
			}
		}
		if !found {
			return true
		}
	}
	return false
}

func storeLibraries(c config.Config) []store.Library {
	libs := make([]store.Library, len(c.Libraries))
	for i, l := range c.Libraries {
		libs[i] = store.Library{Name: l.Name, Root: l.Root, Kind: l.Kind}
	}
	return libs
}

func target(port int) string { return "http://127.0.0.1:" + strconv.Itoa(port) }

// Apply implements httpapi.Host: check the change, apply it, then restart.
func (s *Supervisor) Apply(ctx context.Context, ch httpapi.Change) error {
	s.applyMu.Lock()
	defer s.applyMu.Unlock()
	app := s.current()
	s.mu.Lock()
	restarting := s.previous != nil
	s.mu.Unlock()
	if app == nil || restarting {
		//lint:ignore ST1005 Apply's errors are shown to the owner as sentences
		return errors.New("Armarium is restarting; try again in a moment")
	}
	old := app.Cfg
	candidate := s.Paths.Config + ".new"
	defer os.Remove(candidate)
	hash, err := config.FilePasswordHash(s.Paths.Config)
	if err != nil {
		return err
	}
	if err := config.WriteManaged(candidate, ch.Settings, s.Paths.Data, hash); err != nil {
		return err
	}
	next, err := config.Load(candidate)
	if err != nil {
		return err
	}
	oldPort, newPort := port(old), port(next)
	// A new port must be free on every address the server will use: for
	// devices at home that includes 0.0.0.0 and 127.0.0.1 (server.Listen). The
	// same port on more addresses can't be checked while this server holds it;
	// the restart checks it and undoes the change if it is taken.
	if newPort != oldPort {
		ln, err := server.Listen(next.Listen)
		if err != nil {
			//lint:ignore ST1005 shown to the owner as a sentence
			return fmt.Errorf("Port %d is in use by another program. Choose another port.", newPort)
		}
		ln.Close()
	}
	wasTS := old.Desktop != nil && old.Desktop.Tailscale
	wantTS := ch.Settings.Tailscale
	tsOwnedOld, tsKnown := false, false
	if wasTS || wantTS {
		if tailscale.CLI() == "" {
			if wantTS {
				return errors.New("Tailscale isn't installed on this computer")
			}
		} else {
			st, err := tailscale.Serve(ctx, target(oldPort))
			tsOwnedOld, tsKnown = err == nil && st.Owned, err == nil
			if err != nil && wantTS && (!wasTS || newPort != oldPort) {
				return errTailscaleUnread
			}
			if wantTS && st.Conflict != "" {
				return errors.New(st.Conflict)
			}
		}
	}
	// Check the whole library change now; the restart makes it once it has the port.
	if err := app.Store.ChangeLibraries(ctx, ch.Renames, ch.Removals, storeLibraries(next), true); err != nil {
		return err
	}
	prev, err := os.ReadFile(s.Paths.Config)
	if err != nil {
		return err
	}
	if err := os.Rename(candidate, s.Paths.Config); err != nil {
		return err
	}
	s.mu.Lock()
	s.previous = prev
	s.pending = &pending{
		renames: ch.Renames, removals: ch.Removals, tsOldPort: oldPort,
		tsOff: tsOwnedOld && (!wantTS || newPort != oldPort),
		tsOn:  wantTS && tsKnown && (!wasTS || newPort != oldPort || !tsOwnedOld),
	}
	s.scanNext = librariesGrew(old.Libraries, next.Libraries, ch.Removals)
	cancel := s.cancelServe
	s.mu.Unlock()
	if ch.StartAtLogin != nil && s.LoginItem != nil {
		if err := s.LoginItem.SetEnabled(*ch.StartAtLogin); err != nil {
			s.Log.Warn("start at login", "err", err)
		}
	}
	// Restart once this request's response is on its way.
	time.AfterFunc(300*time.Millisecond, func() {
		if s.beforeReload != nil {
			s.beforeReload()
		}
		if cancel != nil {
			cancel()
		}
	})
	return nil
}

//lint:ignore ST1005 shown to the owner as a sentence
var errTailscaleUnread = errors.New("Armarium couldn't read Tailscale's serve settings, so it left them alone. Check that Tailscale is running, then save again.")

func (s *Supervisor) updateTailscale(ctx context.Context, off, on bool, oldPort, port int) {
	msg := ""
	if off || on {
		// "/" may have changed since the save: touch it only while it is free or Armarium's.
		st, err := tailscale.Serve(ctx, target(oldPort))
		switch {
		case err != nil:
			off, on, msg = false, false, errTailscaleUnread.Error()
		case st.Conflict != "":
			off, on, msg = false, false, st.Conflict
		case !st.Owned:
			off = false
		}
	}
	if off {
		if err := tailscale.ServeOff(ctx); err != nil {
			s.Log.Warn("tailscale serve off", "err", err)
		}
	}
	if on {
		if err := tailscale.ServeOn(ctx, target(port)); err != nil {
			s.Log.Warn("tailscale serve", "err", err)
			msg = "Tailscale couldn't serve Armarium. Check that HTTPS certificates are on for your tailnet, then run: " + tailscale.ServeCommand(target(port))
		}
	}
	s.mu.Lock()
	s.tsErr = msg
	s.mu.Unlock()
}

// ChooseFolder implements httpapi.Host. The dialog opens where the last
// chosen folder is, so a second library next to the first is one click away.
func (s *Supervisor) ChooseFolder(ctx context.Context) (string, error) {
	s.mu.Lock()
	last := s.lastFolder
	s.mu.Unlock()
	path, err := pickFolder(ctx, startFolder(last))
	if err == nil && path != "" {
		s.mu.Lock()
		s.lastFolder = path
		s.mu.Unlock()
	}
	return path, err
}

var pickFolder = chooseFolder // a test hook

// startFolder is where the dialog opens after last was chosen: the folder that
// holds it, or "" (the system's choice) when that is gone.
func startFolder(last string) string {
	if last == "" {
		return ""
	}
	for _, dir := range []string{filepath.Dir(last), last} {
		if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
			return dir
		}
	}
	return ""
}

// Tailscale implements httpapi.Host.
func (s *Supervisor) Tailscale(ctx context.Context) httpapi.TailscaleStatus {
	st := httpapi.TailscaleStatus{Available: tailscale.CLI() != ""}
	if !st.Available {
		return st
	}
	if st.Name = tailscale.Name(ctx); st.Name == "" {
		return st
	}
	p := config.DefaultPort
	if a := s.current(); a != nil {
		p = port(a.Cfg)
	}
	if ss, err := tailscale.Serve(ctx, target(p)); err == nil {
		st.Serving, st.Conflict = ss.Owned, ss.Conflict
	}
	s.mu.Lock()
	if s.tsErr != "" && !st.Serving {
		st.Conflict = s.tsErr
	}
	s.mu.Unlock()
	return st
}

// friendly turns a start-up error into a sentence for the tray and Settings.
func friendly(err error) string {
	msg := err.Error()
	if !server.AddrInUse(err) && !strings.Contains(msg, "address already in use") && !strings.Contains(msg, "Only one usage of each socket address") {
		return msg
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "listen" && op.Addr != nil {
		if _, p, err := net.SplitHostPort(op.Addr.String()); err == nil {
			return fmt.Sprintf("Port %s is in use by another program. Quit it, or choose another port in Settings.", p)
		}
	}
	// "listen tcp 127.0.0.1:8580: bind: address already in use"
	if _, rest, ok := strings.Cut(msg, "listen tcp "); ok {
		addr, _, _ := strings.Cut(rest, ": ")
		if _, p, err := net.SplitHostPort(addr); err == nil {
			return fmt.Sprintf("Port %s is in use by another program. Quit it, or choose another port in Settings.", p)
		}
	}
	return "Armarium's port is in use by another program. Quit it, or choose another port in Settings."
}
