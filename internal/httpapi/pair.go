package httpapi

import (
	"net"
	"net/http"
	"slices"
	"strconv"

	"github.com/c0ze/armarium/internal/config"
)

// pairReaders are the Skrivist apps Admin can pair. All of them open
// skrivist-<app>://pair#opds=<catalogue>: the iPhone, iPad and Android apps
// scan it as a QR code (Add library → Scan QR code), and the Mac and Windows
// apps open it as a link on this computer.
var pairReaders = []struct {
	ID, Name, URL string
	Desktop       bool
}{
	{"comics", "Skrivist Comics", "skrivist-comics://pair", false},
	{"books", "Skrivist Books", "skrivist-books://pair", false},
	{"comics-desktop", "Skrivist Comics for Mac and Windows", "skrivist-comics://pair", true},
	{"books-desktop", "Skrivist Books for Mac and Windows", "skrivist-books://pair", true},
}

type pairReader struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	Origin      string `json:"origin"`
	CORSAllowed bool   `json:"corsAllowed"`
	Desktop     bool   `json:"desktop"`
	// Missing lists the exact cors_origins entries still to add.
	Missing []string `json:"missing"`
}

type pairInfo struct {
	PublicURL string `json:"publicUrl"`
	// LocalURL is this computer's own address for the desktop readers, set
	// only when the desktop app runs Armarium and the page is open on the
	// same computer. The LAN address in PublicURL changes with the network
	// and goes away when Armarium is set back to this computer only.
	LocalURL string       `json:"localUrl,omitempty"`
	Readers  []pairReader `json:"readers"`
}

func (s *Server) getPair(w http.ResponseWriter, r *http.Request) {
	allowed := func(o string) bool { return slices.Contains(s.Cfg.CORSOrigins, o) }
	info := pairInfo{PublicURL: s.Cfg.PublicURL, Readers: []pairReader{}}
	// A server without the desktop app (Docker, the command line) leaves it
	// out: there "this computer" is the browser's, not the server's.
	if s.Host != nil && onThisComputer(r) {
		info.LocalURL = "http://127.0.0.1:" + strconv.Itoa(s.listenPort(r))
	}
	for _, p := range pairReaders {
		reader := pairReader{ID: p.ID, Name: p.Name, URL: p.URL, Desktop: p.Desktop, Missing: []string{}}
		// The phone apps are native HTTP clients: they send no Origin, so CORS
		// doesn't apply. The desktop apps load Armarium from a webview.
		if p.Desktop {
			// macOS sends tauri://localhost; Windows http://tauri.localhost, or
			// https://tauri.localhost in builds that use useHttpsScheme.
			if !allowed("tauri://localhost") {
				reader.Missing = append(reader.Missing, "tauri://localhost")
			}
			if !allowed("http://tauri.localhost") && !allowed("https://tauri.localhost") {
				reader.Missing = append(reader.Missing, "http://tauri.localhost")
			}
		}
		reader.CORSAllowed = len(reader.Missing) == 0
		info.Readers = append(info.Readers, reader)
	}
	writeJSON(w, http.StatusOK, info)
}

// listenPort is the port this request reached the server on; the config's
// port where the connection doesn't say (tests).
func (s *Server) listenPort(r *http.Request) int {
	if a, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr); ok && a.Port != 0 {
		return a.Port
	}
	if p := s.Cfg.Settings().Port; p != 0 {
		return p
	}
	return config.DefaultPort
}
