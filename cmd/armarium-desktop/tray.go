package main

import (
	"context"
	"log/slog"
	"runtime"
	"sync"
	"time"

	"fyne.io/systray"
	"github.com/c0ze/armarium/internal/desktop"
)

type tray struct {
	paths   desktop.Paths
	log     *slog.Logger
	sup     *desktop.Supervisor
	cancel  context.CancelFunc
	stopped chan struct{}
	titles  chan string // the status line's next text; see setStatus

	mu         sync.Mutex
	openedOnce bool
}

const (
	statusRunning  = "Armarium is running"
	statusScanning = "Scanning your library…"
	statusSetup    = "Finish setup in your browser"
	statusStarting = "Starting…"
)

func (t *tray) ready(ctx context.Context) {
	if runtime.GOOS == "darwin" {
		systray.SetTemplateIcon(trayMac, trayMac)
	} else {
		systray.SetIcon(trayWin)
	}
	systray.SetTooltip("Armarium")
	listenForReopen(func() { t.browse("/") })

	open := systray.AddMenuItem("Open Armarium", "Open your library in the browser")
	pair := systray.AddMenuItem("Pair a phone…", "Show the QR code for the Skrivist apps")
	settings := systray.AddMenuItem("Settings…", "Libraries, who can read, password")
	status := systray.AddMenuItem(statusStarting, "")
	status.Disable()
	// The only caller of SetTitle: systray doesn't guard the title against
	// two callers, and on macOS the call waits for the main thread.
	go func() {
		for s := range t.titles {
			status.SetTitle(s)
		}
	}()
	systray.AddSeparator()
	login := systray.AddMenuItemCheckbox("Start at login", "Start Armarium when you log in", false)
	if t.sup.LoginItem == nil {
		login.Hide()
	} else if t.sup.LoginItem.Enabled() {
		login.Check()
	}
	logs := systray.AddMenuItem("Show log folder", "")
	systray.AddSeparator()
	quit := systray.AddMenuItem("Quit Armarium", "Stop serving your library")

	go func() {
		defer close(t.stopped)
		if err := t.sup.Run(ctx); err != nil {
			t.log.Error("supervisor", "err", err)
			t.setStatus("Stopped: " + err.Error())
		}
	}()
	go t.watchScans(ctx)

	go func() {
		for {
			select {
			case <-open.ClickedCh:
				t.browse("/")
			case <-pair.ClickedCh:
				// The page scrolls to the pairing section itself, also while
				// its lists are still loading. This opens a new browser tab
				// each time: the OS hands a URL to the default browser
				// (open, or FileProtocolHandler on Windows), and no browser
				// lets that reuse a tab already showing Armarium.
				t.browse("/admin#pair")
			case <-settings.ClickedCh:
				t.browse("/settings")
			case <-login.ClickedCh:
				on := !login.Checked()
				if err := t.sup.LoginItem.SetEnabled(on); err != nil {
					t.log.Warn("start at login", "err", err)
					continue
				}
				if on {
					login.Check()
				} else {
					login.Uncheck()
				}
			case <-logs.ClickedCh:
				desktop.OpenFolder(t.paths.Logs)
			case <-quit.ClickedCh:
				t.setStatus("Stopping…")
				t.cancel()
				select { // let the server close the database
				case <-t.stopped:
				case <-time.After(15 * time.Second):
				}
				systray.Quit()
				return
			}
		}
	}()
}

// exit runs when the app is quitting by any route (the menu, logout, a quit
// Apple Event): stop the server so the database closes cleanly.
//
// It runs on the main thread, and systray applies menu changes there and
// waits for them, so nothing the server needs to stop may wait on the menu:
// setStatus only hands the text over.
func (t *tray) exit() {
	t.cancel()
	select {
	case <-t.stopped:
	case <-time.After(15 * time.Second):
	}
}

// browse opens a page of the running Armarium, or setup while it isn't set up.
func (t *tray) browse(path string) {
	st := t.sup.State()
	switch {
	case st.SetupURL != "":
		desktop.OpenBrowser(st.SetupURL)
	case st.URL != "":
		desktop.OpenBrowser(st.URL + path)
	}
}

func (t *tray) onState(st desktop.State) {
	switch {
	case st.Err != "" && !st.Running:
		t.setStatus("Stopped: " + st.Err)
	case st.Err != "":
		t.setStatus(st.Err)
	case st.SetupURL != "":
		t.setStatus(statusSetup)
		t.mu.Lock()
		first := !t.openedOnce
		t.openedOnce = true
		t.mu.Unlock()
		if first {
			desktop.OpenBrowser(st.SetupURL)
		}
	case st.Running:
		t.setStatus(statusRunning)
	default:
		t.setStatus(statusStarting)
	}
}

func (t *tray) watchScans(ctx context.Context) {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	scanning := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			now := t.sup.Scanning()
			if now == scanning {
				continue
			}
			scanning = now
			if now {
				t.setStatus(statusScanning)
			} else {
				t.onState(t.sup.State())
			}
		}
	}
}

// setStatus hands the status line's text to the goroutine that sets it and
// never waits: a text not yet shown is replaced by the newer one.
func (t *tray) setStatus(s string) {
	for {
		select {
		case t.titles <- s:
			return
		default:
		}
		select {
		case <-t.titles:
		default:
		}
	}
}
