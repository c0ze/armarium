package desktop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/c0ze/armarium/internal/config"
	"github.com/c0ze/armarium/internal/httpapi"
	"github.com/c0ze/armarium/internal/scan"
	"github.com/c0ze/armarium/internal/store"
	tu "github.com/c0ze/armarium/internal/testutil"
)

func TestPathsFor(t *testing.T) {
	env := map[string]string{"LOCALAPPDATA": `C:\Users\ana\AppData\Local`}
	getenv := func(k string) string { return env[k] }
	w, err := pathsFor("windows", getenv, `C:\Users\ana`)
	if err != nil {
		t.Fatal(err)
	}
	if w.Config != filepath.Join(`C:\Users\ana\AppData\Local`, "Armarium", "armarium.toml") ||
		w.Data != filepath.Join(`C:\Users\ana\AppData\Local`, "Armarium", "data") ||
		w.Logs != filepath.Join(`C:\Users\ana\AppData\Local`, "Armarium", "logs") {
		t.Errorf("windows: %+v", w)
	}
	m, _ := pathsFor("darwin", getenv, "/Users/ana")
	support := filepath.Join("/Users/ana", "Library", "Application Support", "Armarium")
	if m.Config != filepath.Join(support, "armarium.toml") || m.Data != filepath.Join(support, "data") ||
		m.Logs != filepath.Join("/Users/ana", "Library", "Logs", "Armarium") {
		t.Errorf("darwin: %+v", m)
	}
	if _, err := pathsFor("windows", func(string) string { return "" }, `C:\Users\ana`); err == nil {
		t.Error("windows without LOCALAPPDATA")
	}
}

func TestLockExclusive(t *testing.T) {
	dir := t.TempDir()
	release, err := Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(dir); !errors.Is(err, ErrRunning) {
		t.Fatalf("second lock: %v", err)
	}
	release()
	again, err := Lock(dir)
	if err != nil {
		t.Fatalf("after release: %v", err)
	}
	again()
}

func TestLogFileRotates(t *testing.T) {
	dir := t.TempDir()
	f, err := NewLogFile(dir, 100, 2)
	if err != nil {
		t.Fatal(err)
	}
	line := strings.Repeat("x", 39) + "\n"
	for range 8 { // 320 bytes: rotates at 100
		io.WriteString(f, line)
	}
	f.Close()
	names, _ := filepath.Glob(filepath.Join(dir, "armarium*.log"))
	want := []string{"armarium.1.log", "armarium.2.log", "armarium.log"}
	var got []string
	for _, n := range names {
		got = append(got, filepath.Base(n))
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("files %v", got)
	}
	for _, n := range names {
		if fi, _ := os.Stat(n); fi.Size() > 100 {
			t.Errorf("%s is %d bytes", n, fi.Size())
		}
	}
}

// The first lines reach armarium.log, flushed, right after a start: no
// settings save or restart is needed (REPLY-31 §4).
func TestLogFileFlushesSoonAfterWriting(t *testing.T) {
	dir := t.TempDir()
	w, err := NewLogFile(dir, 1<<20, 2)
	if err != nil {
		t.Fatal(err)
	}
	l := w.(*logFile)
	synced := make(chan struct{}, 8)
	l.mu.Lock()
	l.sync = func(f *os.File) error { synced <- struct{}{}; return f.Sync() }
	l.mu.Unlock()
	log := slog.New(slog.NewTextHandler(w, nil))
	log.Info("armarium desktop starting")
	log.Info("armarium listening")
	select {
	case <-synced:
	case <-time.After(5 * time.Second):
		t.Fatal("the log was not flushed after its first lines")
	}
	name := filepath.Join(dir, "armarium.log")
	data, _ := os.ReadFile(name)
	if fi, err := os.Stat(name); err != nil || fi.Size() != int64(len(data)) ||
		!strings.Contains(string(data), "armarium desktop starting") || !strings.Contains(string(data), "armarium listening") {
		t.Fatalf("log after flush: %v %q", err, data)
	}
	// Lines after the flush go on into the same file.
	log.Info("scan done")
	w.Close()
	if data, _ := os.ReadFile(name); !strings.Contains(string(data), "scan done") || strings.Count(string(data), "\n") != 3 {
		t.Fatalf("log after close: %q", data)
	}
	select {
	case <-synced:
	default:
		t.Fatal("Close did not sync")
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

// harness runs a Supervisor in temp folders and records its states.
type harness struct {
	t      *testing.T
	s      *Supervisor
	mu     sync.Mutex
	states []State
	done   chan error
	cancel context.CancelFunc
}

func start(t *testing.T) *harness { t.Helper(); return startIn(t, t.TempDir(), freePort(t)) }

// startIn runs a Supervisor on the config and data in dir, as a new run of the app.
func startIn(t *testing.T, dir string, port int) *harness {
	t.Helper()
	h := &harness{t: t, done: make(chan error, 1)}
	h.s = &Supervisor{
		Paths:       Paths{Config: filepath.Join(dir, "armarium.toml"), Data: filepath.Join(dir, "data"), Logs: filepath.Join(dir, "logs")},
		Log:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		DefaultPort: port,
		OnState: func(st State) {
			h.mu.Lock()
			h.states = append(h.states, st)
			h.mu.Unlock()
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	h.cancel = cancel
	go func() { h.done <- h.s.Run(ctx) }()
	t.Cleanup(h.stop)
	h.wait(func(st State) bool { return st.Running })
	return h
}

// stop quits the app the way the tray's Quit does.
func (h *harness) stop() {
	h.cancel()
	select {
	case err, ok := <-h.done:
		if ok {
			close(h.done)
			if err != nil {
				h.t.Error(err)
			}
		}
	case <-time.After(10 * time.Second):
		h.t.Error("supervisor did not stop")
	}
}

// wait returns the first state after `after` that matches.
func (h *harness) waitFrom(after int, ok func(State) bool) (State, int) {
	h.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		h.mu.Lock()
		for i := after; i < len(h.states); i++ {
			if ok(h.states[i]) {
				st := h.states[i]
				h.mu.Unlock()
				return st, i + 1
			}
		}
		h.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.t.Fatalf("state not reached; states: %+v", h.states)
	return State{}, 0
}

func (h *harness) wait(ok func(State) bool) State { st, _ := h.waitFrom(0, ok); return st }

func (h *harness) count() int { h.mu.Lock(); defer h.mu.Unlock(); return len(h.states) }

func TestSupervisorFirstRunWritesManagedConfig(t *testing.T) {
	h := start(t)
	st := h.wait(func(st State) bool { return st.SetupURL != "" })
	if !strings.Contains(st.SetupURL, "/setup#code=") || !strings.HasPrefix(st.URL, "http://127.0.0.1:") {
		t.Fatalf("state %+v", st)
	}
	c, err := config.Load(h.s.Paths.Config)
	if err != nil {
		t.Fatal(err)
	}
	if c.Desktop == nil || c.Desktop.Network != "local" || c.Desktop.Port != h.s.DefaultPort {
		t.Fatalf("config %+v", c.Desktop)
	}
}

// A Settings save restarts the server in this run of the app and keeps the
// browser logged in (REPLY-31 §7). Quitting the app and starting it again
// ends the browser sessions but keeps API tokens (REPLY-31 §10).
func TestBrowserSessionsLastAsLongAsTheApp(t *testing.T) {
	dir := t.TempDir()
	h := startIn(t, dir, freePort(t))
	ctx := context.Background()
	st := h.s.current().Store
	if err := st.AddSession(ctx, "session-digest", time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddToken(ctx, "phone", "token-digest"); err != nil {
		t.Fatal(err)
	}
	newPort := freePort(t)
	h.apply(httpapi.Change{Settings: config.Settings{Network: "local", Port: newPort}})
	if ok, err := h.s.current().Store.SessionValid(ctx, "session-digest"); err != nil || !ok {
		t.Fatalf("the Settings restart logged the browser out: %v %v", ok, err)
	}
	h.stop()

	again := startIn(t, dir, freePort(t))
	st = again.s.current().Store
	if ok, err := st.SessionValid(ctx, "session-digest"); err != nil || ok {
		t.Fatalf("a session of the last run is still valid: %v %v", ok, err)
	}
	if ok, err := st.TokenValid(ctx, "token-digest"); err != nil || !ok {
		t.Fatalf("an API token was lost: %v %v", ok, err)
	}
	// A session made in this run survives this run's restarts.
	if err := st.AddSession(ctx, "new-session", time.Hour); err != nil {
		t.Fatal(err)
	}
	again.apply(httpapi.Change{Settings: config.Settings{Network: "local", Port: freePort(t)}})
	if ok, _ := again.s.current().Store.SessionValid(ctx, "new-session"); !ok {
		t.Fatal("a session of this run ended at a Settings restart")
	}
}

func comicsFolder(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	tu.WriteZip(t, dir, "Saga/Saga #01.cbz", tu.Entry{Name: "1.png", Data: tu.PNG(2, 2, 1)})
	tu.WriteZip(t, dir, "Saga/Saga #02.cbz", tu.Entry{Name: "1.png", Data: tu.PNG(2, 2, 1)})
	return dir
}

// apply saves ch and waits for the server to come back on the new config.
func (h *harness) apply(ch httpapi.Change) {
	h.t.Helper()
	n := h.count()
	if err := h.s.Apply(context.Background(), ch); err != nil {
		h.t.Fatal(err)
	}
	h.waitFrom(n, func(st State) bool { return !st.Running })
	h.waitFrom(n, func(st State) bool { return st.Running })
}

func (h *harness) items() map[string]int {
	h.t.Helper()
	a := h.s.current()
	// The supervisor may already be scanning a new library; wait and scan again.
	for {
		err := a.Scanner.Run(context.Background(), "")
		if err == nil {
			break
		}
		if !errors.Is(err, scan.ErrRunning) {
			h.t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	counts, err := a.Store.LibraryItemCounts(context.Background())
	if err != nil {
		h.t.Fatal(err)
	}
	return counts
}

func TestApplyAddsLibraryAndReloads(t *testing.T) {
	h := start(t)
	comics := comicsFolder(t)
	s := config.Settings{Network: "local", Port: h.s.DefaultPort, Libraries: []config.Library{{Name: "Comics", Root: comics, Kind: "comics"}}}
	h.apply(httpapi.Change{Settings: s})
	if got := h.items(); got["Comics"] != 2 {
		t.Fatalf("items %v", got)
	}
	c, _ := config.Load(h.s.Paths.Config)
	if len(c.Libraries) != 1 || c.Libraries[0].Root != comics {
		t.Fatalf("config libraries %+v", c.Libraries)
	}
}

func TestApplyRenameKeepsItems(t *testing.T) {
	h := start(t)
	comics := comicsFolder(t)
	s := config.Settings{Network: "local", Port: h.s.DefaultPort, Libraries: []config.Library{{Name: "Comics", Root: comics, Kind: "comics"}}}
	h.apply(httpapi.Change{Settings: s})
	before := h.items()["Comics"]
	s.Libraries[0].Name = "Graphic novels"
	h.apply(httpapi.Change{Settings: s, Renames: map[string]string{"Comics": "Graphic novels"}})
	got := h.items()
	if got["Graphic novels"] != before || got["Comics"] != 0 {
		t.Fatalf("after rename %v (before %d)", got, before)
	}
}

func TestApplyRemovalDeletes(t *testing.T) {
	h := start(t)
	comics := comicsFolder(t)
	s := config.Settings{Network: "local", Port: h.s.DefaultPort, Libraries: []config.Library{{Name: "Comics", Root: comics, Kind: "comics"}}}
	h.apply(httpapi.Change{Settings: s})
	h.items()
	s.Libraries = nil
	h.apply(httpapi.Change{Settings: s, Removals: []string{"Comics"}})
	if got := h.items(); len(got) != 0 {
		t.Fatalf("after removal %v", got)
	}
}

func TestApplyRemoveAndAddSameFolderScansFresh(t *testing.T) {
	h := start(t)
	comics := comicsFolder(t)
	s := config.Settings{Network: "local", Port: h.s.DefaultPort, Libraries: []config.Library{{Name: "Comics", Root: comics, Kind: "comics"}}}
	h.apply(httpapi.Change{Settings: s})
	h.items()
	old, _, err := h.s.current().Store.Items(context.Background(), store.ItemFilter{Limit: 100})
	if err != nil || len(old) != 2 {
		t.Fatalf("items before: %v %v", old, err)
	}
	// Removed and added back in one save, under the same name: the old items
	// go, and the restart scans the folder as a new library.
	h.apply(httpapi.Change{Settings: s, Removals: []string{"Comics"}})
	var got []store.Item
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if a := h.s.current(); a != nil {
			got, _, _ = a.Store.Items(context.Background(), store.ItemFilter{Limit: 100})
			if len(got) == 2 {
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(got) != 2 {
		t.Fatalf("the folder added back was not scanned after the restart: %v", got)
	}
	for _, it := range got {
		if it.ID == old[0].ID || it.ID == old[1].ID {
			t.Fatalf("item %d survived the removal", it.ID)
		}
	}
}

func TestApplyRefusesBusyPort(t *testing.T) {
	h := start(t)
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	port := busy.Addr().(*net.TCPAddr).Port
	before, _ := os.ReadFile(h.s.Paths.Config)
	err = h.s.Apply(context.Background(), httpapi.Change{Settings: config.Settings{Network: "local", Port: port}})
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("Port %d is in use", port)) {
		t.Fatalf("apply: %v", err)
	}
	if after, _ := os.ReadFile(h.s.Paths.Config); string(after) != string(before) {
		t.Fatal("config changed")
	}
}

func TestApplyRollsBackWhenListenFails(t *testing.T) {
	h := start(t)
	oldURL := h.wait(func(st State) bool { return st.Running }).URL
	before, _ := os.ReadFile(h.s.Paths.Config)
	newPort := freePort(t)
	var squatter net.Listener
	h.s.beforeReload = func() { // the port is taken between the check and the restart
		squatter, _ = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", newPort))
	}
	defer func() {
		if squatter != nil {
			squatter.Close()
		}
	}()
	n := h.count()
	if err := h.s.Apply(context.Background(), httpapi.Change{Settings: config.Settings{Network: "local", Port: newPort}}); err != nil {
		t.Fatal(err)
	}
	st, _ := h.waitFrom(n, func(st State) bool { return st.Running && st.Err != "" })
	if st.URL != oldURL || !strings.Contains(st.Err, "in use") {
		t.Fatalf("after failed reload: %+v (old %s)", st, oldURL)
	}
	if after, _ := os.ReadFile(h.s.Paths.Config); string(after) != string(before) {
		t.Fatal("the previous config was not restored")
	}
}

// Devices at home listens on every address. A program holding only the IPv4
// side of the port must be noticed at the save (REPLY-31 §8): on Windows the
// dual-stack listen succeeds beside it and the browser's 127.0.0.1 hangs.
func TestApplyRefusesPortHeldOnlyOnIPv4(t *testing.T) {
	h := start(t)
	busy, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	port := busy.Addr().(*net.TCPAddr).Port
	before, _ := os.ReadFile(h.s.Paths.Config)
	err = h.s.Apply(context.Background(), httpapi.Change{Settings: config.Settings{Network: "home", Port: port}})
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("Port %d is in use", port)) {
		t.Fatalf("apply: %v", err)
	}
	if after, _ := os.ReadFile(h.s.Paths.Config); string(after) != string(before) {
		t.Fatal("config changed")
	}
}

// The same holder appearing between the save and the restart: the start
// refuses the port and the change is undone.
func TestApplyUndoesHomeWhenIPv4SideTakenAtRestart(t *testing.T) {
	h := start(t)
	oldURL := h.wait(func(st State) bool { return st.Running }).URL
	before, _ := os.ReadFile(h.s.Paths.Config)
	newPort := freePort(t)
	var squatter net.Listener
	h.s.beforeReload = func() { squatter, _ = net.Listen("tcp4", fmt.Sprintf("0.0.0.0:%d", newPort)) }
	defer func() {
		if squatter != nil {
			squatter.Close()
		}
	}()
	n := h.count()
	if err := h.s.Apply(context.Background(), httpapi.Change{Settings: config.Settings{Network: "home", Port: newPort}}); err != nil {
		t.Fatal(err)
	}
	st, _ := h.waitFrom(n, func(st State) bool { return st.Running && st.Err != "" })
	if st.URL != oldURL || !strings.Contains(st.Err, fmt.Sprintf("Port %d is in use", newPort)) {
		t.Fatalf("after failed reload: %+v (old %s)", st, oldURL)
	}
	if after, _ := os.ReadFile(h.s.Paths.Config); string(after) != string(before) {
		t.Fatal("the previous config was not restored")
	}
}

// The folder dialog opens where the last chosen folder is (REPLY-33 §2).
func TestChooseFolderStartsNextToTheLastChoice(t *testing.T) {
	parent := t.TempDir()
	books := filepath.Join(parent, "Books")
	os.Mkdir(books, 0o755)
	var starts []string
	answer := books
	defer func(old func(context.Context, string) (string, error)) { pickFolder = old }(pickFolder)
	pickFolder = func(_ context.Context, start string) (string, error) {
		starts = append(starts, start)
		if answer == "" {
			return "", httpapi.ErrCancelled
		}
		return answer, nil
	}
	s := &Supervisor{}
	ctx := context.Background()
	if p, err := s.ChooseFolder(ctx); err != nil || p != books {
		t.Fatalf("first pick: %q %v", p, err)
	}
	answer = "" // cancelled: the last choice stays
	s.ChooseFolder(ctx)
	s.ChooseFolder(ctx)
	if len(starts) != 3 || starts[0] != "" || starts[1] != parent || starts[2] != parent {
		t.Fatalf("dialog started in %q", starts)
	}
	if got := startFolder(filepath.Join(t.TempDir(), "gone", "Comics")); got != "" {
		t.Fatalf("a vanished folder: %q", got)
	}
}

func TestOpenBrowserCommand(t *testing.T) {
	name, args := browserCommand("darwin", "http://127.0.0.1:8580/")
	if name != "open" || len(args) != 1 {
		t.Errorf("darwin: %s %v", name, args)
	}
	name, args = browserCommand("windows", "http://127.0.0.1:8580/")
	if name != "rundll32" || args[0] != "url.dll,FileProtocolHandler" {
		t.Errorf("windows: %s %v", name, args)
	}
	_ = runtime.GOOS
}

func TestFriendly(t *testing.T) {
	if got := friendly(errors.New("listen tcp 127.0.0.1:8581: bind: address already in use")); !strings.HasPrefix(got, "Port 8581 is in use") {
		t.Errorf("%q", got)
	}
	if got := friendly(errors.New("listen tcp :8580: bind: Only one usage of each socket address (protocol/network address/port) is normally permitted.")); !strings.HasPrefix(got, "Port 8580 is in use") {
		t.Errorf("%q", got)
	}
	probe := &net.OpError{Op: "listen", Net: "tcp4", Addr: &net.TCPAddr{IP: net.IPv4zero, Port: 8590}, Err: os.NewSyscallError("bind", syscall.EADDRINUSE)}
	if got := friendly(probe); !strings.HasPrefix(got, "Port 8590 is in use") {
		t.Errorf("%q", got)
	}
	if got := friendly(errors.New("config: bad")); got != "config: bad" {
		t.Errorf("%q", got)
	}
}

func TestApplyScansNewLibraryAfterRestart(t *testing.T) {
	h := start(t)
	comics := comicsFolder(t)
	s := config.Settings{Network: "local", Port: h.s.DefaultPort, Libraries: []config.Library{{Name: "Comics", Root: comics, Kind: "comics"}}}
	h.apply(httpapi.Change{Settings: s})
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if a := h.s.current(); a != nil {
			if counts, _ := a.Store.LibraryItemCounts(context.Background()); counts["Comics"] == 2 {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the new library was not scanned after the restart")
}

func TestApplyRollbackUndoesLibraryChanges(t *testing.T) {
	h := start(t)
	comics := comicsFolder(t)
	s := config.Settings{Network: "local", Port: h.s.DefaultPort, Libraries: []config.Library{{Name: "Comics", Root: comics, Kind: "comics"}}}
	h.apply(httpapi.Change{Settings: s})
	h.items()
	newPort := freePort(t)
	var squatter net.Listener
	h.s.beforeReload = func() { squatter, _ = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", newPort)) }
	defer func() {
		if squatter != nil {
			squatter.Close()
		}
	}()
	// A rename and a new library on a port that is taken at the restart.
	next := s
	next.Port = newPort
	next.Libraries = []config.Library{{Name: "Graphic novels", Root: comics, Kind: "comics"}, {Name: "More", Root: comicsFolder(t), Kind: "comics"}}
	n := h.count()
	if err := h.s.Apply(context.Background(), httpapi.Change{Settings: next, Renames: map[string]string{"Comics": "Graphic novels"}}); err != nil {
		t.Fatal(err)
	}
	st, _ := h.waitFrom(n, func(st State) bool { return st.Running || st.Err != "" })
	if !st.Running || !strings.Contains(st.Err, "in use") {
		t.Fatalf("the old settings did not start again: %+v", st)
	}
	if got := h.items(); got["Comics"] != 2 || len(got) != 1 {
		t.Fatalf("after rollback %v", got)
	}
}

func TestApplyDuplicateRemovalAndPendingRestart(t *testing.T) {
	h := start(t)
	comics := comicsFolder(t)
	s := config.Settings{Network: "local", Port: h.s.DefaultPort, Libraries: []config.Library{{Name: "Comics", Root: comics, Kind: "comics"}}}
	h.apply(httpapi.Change{Settings: s})
	h.items()
	s.Libraries = nil
	n := h.count()
	if err := h.s.Apply(context.Background(), httpapi.Change{Settings: s, Removals: []string{"Comics", "Comics"}}); err != nil {
		t.Fatal(err)
	}
	// A second save before the restart would race the first one's config.
	if err := h.s.Apply(context.Background(), httpapi.Change{Settings: s}); err == nil {
		t.Fatal("a second Apply before the restart was accepted")
	}
	h.waitFrom(n, func(st State) bool { return !st.Running })
	h.waitFrom(n, func(st State) bool { return st.Running })
	if got := h.items(); len(got) != 0 {
		t.Fatalf("after removal %v", got)
	}
}

// fakeTailscale puts a tailscale command on PATH that answers `serve status`
// with status and logs every call.
func fakeTailscale(t *testing.T, status string) func() string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script")
	}
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	script := "#!/bin/sh\necho \"$*\" >> '" + calls + "'\nif [ \"$1 $2\" = \"serve status\" ]; then " + status + "; fi\n"
	if err := os.WriteFile(filepath.Join(dir, "tailscale"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	return func() string { b, _ := os.ReadFile(calls); return string(b) }
}

func TestApplyRefusesTailscaleWithoutOwnership(t *testing.T) {
	h := start(t)
	foreign := `echo '{"Web":{"m.ts.net:443":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:1"}}}}}'`
	for name, status := range map[string]string{"status fails": "exit 1", "foreign root": foreign} {
		calls := fakeTailscale(t, status)
		// Enabling Tailscale together with a port change.
		err := h.s.Apply(context.Background(), httpapi.Change{Settings: config.Settings{Network: "local", Port: freePort(t), Tailscale: true}})
		if err == nil {
			t.Fatalf("%s: apply accepted", name)
		}
		if c := calls(); strings.Contains(c, "--bg") {
			t.Fatalf("%s: serve was changed: %s", name, c)
		}
	}
}

func TestApplyKeepsConfigPasswordHash(t *testing.T) {
	h := start(t)
	b, _ := os.ReadFile(h.s.Paths.Config)
	header, rest, _ := strings.Cut(string(b), "\n\n")
	edited := header + "\n\npassword_hash = \"$argon2id$from-file\"\n" + rest
	if err := os.WriteFile(h.s.Paths.Config, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	h.apply(httpapi.Change{Settings: config.Settings{Network: "local", Port: h.s.DefaultPort}})
	if c, err := config.Load(h.s.Paths.Config); err != nil || c.PasswordHash != "$argon2id$from-file" {
		t.Fatalf("password_hash after a save: %q, %v", c.PasswordHash, err)
	}
}

func TestEncodedCommandIsUTF16LEBase64(t *testing.T) {
	// "a\"ğ" in UTF-16LE: 61 00 22 00 1f 01.
	if got, want := encodedCommand("a\"ğ"), "YQAiAB8B"; got != want {
		t.Fatalf("encodedCommand = %q, want %q", got, want)
	}
}
