package config

import (
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLoadAppliesFileEnvAndValidation(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "armarium.toml")
	os.WriteFile(p, []byte(`
listen = "0.0.0.0:9000"
[[library]]
name = "Comics"
root = "comics"
kind = "comics"
`), 0o600)
	t.Setenv("ARMARIUM_ALLOWED_HOSTS", "nas.local, armarium.example:443")
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != "0.0.0.0:9000" || len(c.AllowedHosts) != 2 || c.AllowedHosts[1] != "armarium.example:443" {
		t.Fatalf("unexpected %+v", c)
	}
	if !filepath.IsAbs(c.Libraries[0].Root) {
		t.Fatalf("root not absolute: %s", c.Libraries[0].Root)
	}
	if c.Limits.MaxEntryBytes != 32<<20 {
		t.Fatal("defaults lost")
	}
}

func TestLoadRejectsBadConfig(t *testing.T) {
	cases := map[string]string{
		"bad kind":       "[[library]]\nname='a'\nroot='/x'\nkind='movies'\n",
		"dup name":       "[[library]]\nname='a'\nroot='/x'\nkind='books'\n[[library]]\nname='a'\nroot='/y'\nkind='books'\n",
		"bad origin":     "cors_origins=['reader.example']\n",
		"empty hosts":    "allowed_hosts=[]\n",
		"blank host":     "allowed_hosts=[' ']\n",
		"zero entry lim": "[limits]\nmax_entry_bytes = 0\n",
		"neg pixel lim":  "[limits]\nmax_image_pixels = -1\n",
		"zero entries":   "[limits]\nmax_entries = 0\n",
		"bad panelflow":  "panelflow_url = 'https://'\n",
	}
	for name, body := range cases {
		p := filepath.Join(t.TempDir(), "f.toml")
		os.WriteFile(p, []byte(body), 0o600)
		if _, err := Load(p); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestDesktopCORSOrigins(t *testing.T) {
	for _, origin := range []string{"tauri://localhost", "http://tauri.localhost", "https://tauri.localhost"} {
		t.Run(origin, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "f.toml")
			os.WriteFile(p, []byte(fmt.Sprintf("cors_origins = [%q]\n", origin)), 0o600)
			c, err := Load(p)
			if err != nil {
				t.Fatal(err)
			}
			if len(c.CORSOrigins) != 1 || c.CORSOrigins[0] != origin {
				t.Fatalf("origin was changed: %v", c.CORSOrigins)
			}
		})
	}
	for _, origin := range []string{"*", "null", "tauri://evil.example", "tauri://localhost/", "tauri://localhost:1234", "file://", "other://localhost"} {
		t.Run(origin, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "f.toml")
			os.WriteFile(p, []byte(fmt.Sprintf("cors_origins = [%q]\n", origin)), 0o600)
			if _, err := Load(p); err == nil {
				t.Fatal("invalid origin was accepted")
			}
		})
	}
}

func TestShippedExampleAllowsOnlyTheSkrivistDesktopApps(t *testing.T) {
	c, err := Load(filepath.Join("..", "..", "deploy", "armarium.example.toml"))
	if err != nil {
		t.Fatal(err)
	}
	// The phone apps send no Origin; the web readers at *.skriv.ist are closed.
	want := []string{"tauri://localhost", "http://tauri.localhost", "https://tauri.localhost"}
	if !slices.Equal(c.CORSOrigins, want) {
		t.Fatalf("shipped example origins: got %v, want %v", c.CORSOrigins, want)
	}
}

func loadPublicURL(t *testing.T, publicURL string, hosts ...string) (Config, error) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "f.toml")
	body := fmt.Sprintf("public_url = %q\nallowed_hosts = [", publicURL)
	for i, h := range hosts {
		if i > 0 {
			body += ", "
		}
		body += fmt.Sprintf("%q", h)
	}
	os.WriteFile(p, []byte(body+"]\n"), 0o600)
	return Load(p)
}

func TestPublicURL(t *testing.T) {
	hosts := []string{"h", "192.168.1.10", "nas.example", "[2001:db8::1]", "::1", "xn--bcher-kva.example"}
	ok := map[string]string{
		"":                               "",
		"  ":                             "",
		"https://h":                      "https://h",
		"https://h/":                     "https://h",
		"https://h:8443":                 "https://h:8443",
		"https://h:443":                  "https://h",
		"http://h:80":                    "http://h",
		"HTTPS://NAS.Example:443/":       "https://nas.example",
		"http://192.168.1.10:8580":       "http://192.168.1.10:8580",
		"https://h:08443":                "https://h:8443",
		"https://h:0443":                 "https://h",
		"https://[2001:0DB8::0001]:443/": "https://[2001:db8::1]",
		"http://[::1]:8580":              "http://[::1]:8580",
		"https://xn--bcher-kva.example":  "https://xn--bcher-kva.example",
	}
	for in, want := range ok {
		c, err := loadPublicURL(t, in, hosts...)
		if err != nil {
			t.Errorf("%q: %v", in, err)
		} else if c.PublicURL != want {
			t.Errorf("%q: got %q, want %q", in, c.PublicURL, want)
		}
	}
	for _, in := range []string{"h", "ftp://h", "https://u:p@h", "https://h?", "https://h?q=1", "https://h#",
		"https://h/armarium", "https://h:0", "https://h:70000"} {
		if _, err := loadPublicURL(t, in, hosts...); err == nil {
			t.Errorf("%q: expected error", in)
		}
	}
	_, err := loadPublicURL(t, "https://other.example", hosts...)
	if err == nil || !strings.Contains(err.Error(), "public_url") || !strings.Contains(err.Error(), "allowed_hosts") {
		t.Errorf("host not allowed: %v", err)
	}
	_, err = loadPublicURL(t, "https://bücher.example", "bücher.example")
	if err == nil || !strings.Contains(err.Error(), "punycode") {
		t.Errorf("non-ASCII host: %v", err)
	}
}

func TestPublicURLEnv(t *testing.T) {
	t.Setenv("ARMARIUM_PUBLIC_URL", "https://h/")
	c, err := loadPublicURL(t, "", "h")
	if err != nil || c.PublicURL != "https://h" {
		t.Fatalf("env override: %q %v", c.PublicURL, err)
	}
}

func TestTrustedProxies(t *testing.T) {
	p := filepath.Join(t.TempDir(), "armarium.toml")
	write := func(body string) { os.WriteFile(p, []byte(body), 0o600) }
	write(`trusted_proxies = ["10.0.0.0/8", "127.0.0.1", "::1", "fd00::/8"]`)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"10.1.2.3", "127.0.0.1", "::1", "fd00::5"} {
		if !Trusted(c.ProxyPrefixes(), netip.MustParseAddr(s)) {
			t.Errorf("%s should be trusted", s)
		}
	}
	if Trusted(c.ProxyPrefixes(), netip.MustParseAddr("192.0.2.1")) {
		t.Error("192.0.2.1 is not in the list")
	}
	write(`trusted_proxies = ["nas"]`)
	if _, err := Load(p); err == nil {
		t.Fatal("a host name is not a proxy address")
	}
	write(`trusted_proxies = ["10.0.0.0/8"]`)
	t.Setenv("ARMARIUM_TRUSTED_PROXIES", "127.0.0.1, 192.168.0.0/16")
	if c, _ = Load(p); !slices.Equal(c.TrustedProxies, []string{"127.0.0.1", "192.168.0.0/16"}) {
		t.Fatalf("env override: %v", c.TrustedProxies)
	}
}

// A trusted_proxies entry that trusts nothing or every address is a mistake the
// owner should hear about at start, not a silent change in who may spoof headers.
func TestTrustedProxiesRefuseEntriesThatTrustNothingOrEveryone(t *testing.T) {
	p := filepath.Join(t.TempDir(), "armarium.toml")
	os.WriteFile(p, []byte(`trusted_proxies = ["::ffff:172.17.0.1", "::ffff:10.0.0.0/104"]`), 0o600)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"172.17.0.1", "10.9.8.7"} {
		if !Trusted(c.ProxyPrefixes(), netip.MustParseAddr(s)) {
			t.Errorf("%s should be trusted", s)
		}
	}
	for _, entry := range []string{"::ffff:172.17.0.1/32", "0.0.0.0/0", "::/0", "::ffff:0.0.0.0/96"} {
		os.WriteFile(p, []byte(`trusted_proxies = ["`+entry+`"]`), 0o600)
		if _, err := Load(p); err == nil {
			t.Errorf("%s must be refused", entry)
		}
	}
}

func TestCORSOriginsAreCanonical(t *testing.T) {
	p := filepath.Join(t.TempDir(), "armarium.toml")
	os.WriteFile(p, []byte(`cors_origins = ["HTTPS://Books.Reader.Example/", "https://comics.reader.example:443", "TAURI://localhost", "http://[::1]:8080"]`), 0o600)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"https://books.reader.example", "https://comics.reader.example", "tauri://localhost", "http://[::1]:8080"}
	if !slices.Equal(c.CORSOrigins, want) {
		t.Fatalf("got %v, want %v", c.CORSOrigins, want)
	}
	for _, bad := range []string{"https://books.reader.example/app", "https://x.example?y", "https://u@x.example", "https://x.example#f", "https://:443", "https://x.example:99999"} {
		os.WriteFile(p, []byte(`cors_origins = ["`+bad+`"]`), 0o600)
		if _, err := Load(p); err == nil {
			t.Errorf("%q must be rejected: a browser Origin never has a path, query, fragment or user", bad)
		}
	}
}

func TestEnvironmentOverridesAreReported(t *testing.T) {
	p := filepath.Join(t.TempDir(), "armarium.toml")
	os.WriteFile(p, []byte("listen = \"0.0.0.0:9000\"\n"), 0o600)
	t.Setenv("ARMARIUM_LISTEN", "127.0.0.1:1")
	t.Setenv("ARMARIUM_DATA_DIR", "/data") // not in the file: an override of a default, not of the file
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != "127.0.0.1:1" || !slices.Equal(c.Overrides, []string{"listen"}) {
		t.Fatalf("listen %q, overrides %v", c.Listen, c.Overrides)
	}
}
