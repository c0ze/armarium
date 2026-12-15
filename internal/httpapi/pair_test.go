package httpapi

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestPairNeedsTheOwnerSession(t *testing.T) {
	e := newEnv(t)
	if w := e.do(req{path: "/api/pair"}); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", w.Code)
	}
	if w := e.do(req{path: "/api/pair", token: e.token}); w.Code != http.StatusForbidden {
		t.Fatalf("token: %d", w.Code)
	}
	e.login()
	if w := e.do(req{path: "/api/pair", cookie: true}); w.Code != 200 {
		t.Fatalf("session: %d", w.Code)
	}
}

func TestPairPayload(t *testing.T) {
	e := newEnv(t)
	e.login()
	got := decode[map[string]any](t, e.do(req{path: "/api/pair", cookie: true}))
	want := map[string]any{
		"publicUrl": "",
		"readers": []any{
			// Phones: the native apps' own link, and no CORS (they send no Origin).
			map[string]any{"id": "comics", "name": "Skrivist Comics", "url": "skrivist-comics://pair",
				"origin": "", "corsAllowed": true, "desktop": false, "missing": []any{}},
			map[string]any{"id": "books", "name": "Skrivist Books", "url": "skrivist-books://pair",
				"origin": "", "corsAllowed": true, "desktop": false, "missing": []any{}},
			map[string]any{"id": "comics-desktop", "name": "Skrivist Comics for Mac and Windows", "url": "skrivist-comics://pair",
				"origin": "", "corsAllowed": false, "desktop": true, "missing": []any{"tauri://localhost", "http://tauri.localhost"}},
			map[string]any{"id": "books-desktop", "name": "Skrivist Books for Mac and Windows", "url": "skrivist-books://pair",
				"origin": "", "corsAllowed": false, "desktop": true, "missing": []any{"tauri://localhost", "http://tauri.localhost"}},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v\nwant %#v", got, want)
	}
	// Either Windows origin counts: https://tauri.localhost is the useHttpsScheme variant.
	e.srv.Cfg.CORSOrigins = append(e.srv.Cfg.CORSOrigins, "tauri://localhost", "https://tauri.localhost")
	for _, r := range decode[pairInfo](t, e.do(req{path: "/api/pair", cookie: true})).Readers {
		if r.Desktop && (!r.CORSAllowed || len(r.Missing) != 0) {
			t.Errorf("%s with both desktop origins: %+v", r.ID, r)
		}
	}
}

func TestPairEchoesPublicURLAndMatchesOriginsExactly(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.srv.Cfg.PublicURL = "https://armarium.test"
	e.srv.Cfg.CORSOrigins = []string{"tauri://localhost/", "http://tauri.localhost/"}
	got := decode[pairInfo](t, e.do(req{path: "/api/pair", cookie: true}))
	if got.PublicURL != "https://armarium.test" {
		t.Errorf("publicUrl: %q", got.PublicURL)
	}
	for _, r := range got.Readers {
		if r.Desktop && r.CORSAllowed {
			t.Errorf("%s: a trailing-slash cors_origins entry never matches a browser Origin", r.ID)
		}
	}
}

func TestPairNeverPointsAtAWebReader(t *testing.T) {
	e := newEnv(t)
	e.login()
	for _, r := range decode[pairInfo](t, e.do(req{path: "/api/pair", cookie: true})).Readers {
		if r.URL != "skrivist-books://pair" && r.URL != "skrivist-comics://pair" {
			t.Errorf("%s pairs through %q, not a Skrivist app link", r.ID, r.URL)
		}
	}
}

func TestPairLocalURLOnlyForTheDesktopAppOnThisComputer(t *testing.T) {
	e, _ := managedEnv(t)
	e.srv.Cfg.PublicURL = "http://192.168.122.160:8580" // "Devices at home"
	local := req{path: "/api/pair", cookie: true, host: "127.0.0.1:8580", remote: "127.0.0.1:5000"}
	got := decode[pairInfo](t, e.do(local))
	if got.LocalURL != "http://127.0.0.1:8580" || got.PublicURL != "http://192.168.122.160:8580" {
		t.Fatalf("on this computer: %+v", got)
	}
	// The port the request came in on wins over the config's.
	r := httptest.NewRequest("GET", "/api/pair", nil)
	r.Host, r.RemoteAddr = "localhost:9123", "[::1]:5000"
	r.Header.Set("Cookie", e.cookie)
	r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 9123}))
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if got := decode[pairInfo](t, w); got.LocalURL != "http://127.0.0.1:9123" {
		t.Fatalf("listening on 9123: %+v", got)
	}
	// Another device, or this one through tailscale serve: no local address.
	for name, q := range map[string]req{
		"phone":   {path: "/api/pair", cookie: true, remote: "192.168.122.20:5000"},
		"proxied": {path: "/api/pair", cookie: true, host: "127.0.0.1:8580", remote: "127.0.0.1:5000", headers: map[string]string{"X-Forwarded-For": "100.64.0.2"}},
	} {
		if got := decode[pairInfo](t, e.do(q)); got.LocalURL != "" {
			t.Errorf("%s: localUrl %q", name, got.LocalURL)
		}
	}
	// A server without the desktop app: "this computer" is the browser's.
	e.srv.Host = nil
	e.h = e.srv.Handler()
	if got := decode[pairInfo](t, e.do(local)); got.LocalURL != "" {
		t.Errorf("without the desktop app: localUrl %q", got.LocalURL)
	}
}
