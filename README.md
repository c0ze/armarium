# Armarium

A small, self-hosted library server for **comics and ebooks**: point it at your
folders or your Calibre library and read them in the browser, in OPDS apps, or in
guided-view comic readers.

An *armarium* was the cupboard where a medieval monastery kept its books.

**[Project website](https://c0ze.github.io/armarium/)** — why Armarium exists,
basic setup, and reading with Skrivist Books and Comics.

- **Comics:** CBZ and CBR, streamed page by page (OPDS page streaming and a JSON API);
  series come from folders, issue numbers from file names.
- **Books:** EPUB and PDF read in the browser; MOBI, AZW3, FB2, DjVu and anything
  else Calibre holds are offered for download.
- **Calibre libraries:** reads `metadata.db` directly for titles, authors, series,
  tags and covers. One book per item, with its other formats as extra downloads.
  A lightweight stand-in for Calibre-Web's browsing and OPDS.
- **Reading progress** per item that only moves forward unless you reset it, shared
  by the web UI, OPDS page streaming and connected readers.
- **Web UI:** library grid with search and filters, an EPUB reader, a quick comic
  viewer, and an admin page for scanning and API tokens. Works on phones.
- **Installers for Mac and Windows** with a setup page in the browser: pick your
  folders and who can read, set a password, done.
- **Phone pairing:** Admin shows a QR code; scan it in the Skrivist Books or
  Skrivist Comics app for iPhone, iPad or Android (Add library → Scan QR code) and
  your library is added. No addresses or tokens to type.
- **Light on hardware:** one static binary with pure-Go SQLite, about 30–50 MB of
  memory while scanning ten thousand books, incremental scans that only open new or
  changed files, and no background indexing unless you ask for it.
- **Careful with untrusted files:** EPUB content goes through an allowlist sanitizer
  and a strict Content-Security-Policy; archives are bounded in size, entries and
  pixels; every request needs a session or token; Host allowlist, CSRF and CORS
  rules are tested.

What it is not: a metadata manager, a scraper, a multi-user service or a store.
Libraries are mounted read-only; Armarium only writes to its data folder.

## Install

**On a Mac or a Windows PC:** download the installer, open it, and finish setting
up in your browser: an owner password, your folders, and who can read. No
Terminal and no configuration file.

- **Mac** (macOS 13 or later, Apple silicon or Intel): `Armarium-X.Y.Z-macOS.dmg`,
  signed and notarized. Guide: [docs/install-mac.md](docs/install-mac.md).
- **Windows** (10 or 11, 64-bit): `Armarium-Setup-X.Y.Z-x64.exe`, no administrator
  rights needed. Guide: [docs/install-windows.md](docs/install-windows.md).

Both are on the [latest release](https://github.com/c0ze/armarium/releases/latest)
and [armarium.skriv.ist](https://armarium.skriv.ist/). Armarium then runs in the
menu bar or the taskbar's notification area while you're logged in.

**On a NAS or a server** (Docker, Synology, Linux with systemd): see
[docs/deploy.md](docs/deploy.md). Start the container, open the setup link from
its log (`docker logs armarium`), and set the owner password there. Every
setting is explained in [deploy/armarium.example.toml](deploy/armarium.example.toml).

### Read on your phone

- **At home, no HTTPS needed:** in the desktop app's Settings, choose **Devices
  at home**. Then **Pair a phone** (in the menu or Admin), pick Skrivist Comics
  or Skrivist Books, and scan the QR code from the app on the phone (**Add
  library → Scan QR code**).
- **Anywhere, with Tailscale:** tick **Also from anywhere, with Tailscale** in
  Settings; Armarium sets up a private HTTPS address with `tailscale serve`.
- **On a NAS or a server:** set the address the phone uses in `armarium.toml`.
  At home that can be plain HTTP on your network or Tailscale; anywhere else it
  needs HTTPS (a reverse proxy such as Synology's, Caddy or Tailscale Serve):
  ```toml
  allowed_hosts = ["armarium.example.com"]
  public_url    = "https://armarium.example.com"
  ```
  Restart, log in, open **Admin → Pair a phone** and scan the code from the app.

Each pairing gets its own token; revoke it under API tokens in Admin to unpair.
Details in [docs/clients.md](docs/clients.md#pairing-a-phone).

### Read on your Mac or PC

The Skrivist Books and Comics apps for Mac and Windows pair from **Admin → This
computer**: it opens the app with your library filled in, and works over plain
HTTP on your network too. See
[docs/clients.md](docs/clients.md#pairing-this-computer).

The Mac and Windows apps need their origins in `cors_origins`; the example
configuration has them:
```toml
cors_origins = ["tauri://localhost", "http://tauri.localhost", "https://tauri.localhost"]
```
When upgrading an installation older than v0.3.2, add them to your existing
`cors_origins` and restart Armarium; upgrading the binary or Docker image keeps
your configuration.

From source (Go 1.26+, Node 22+):

```bash
make                      # builds web/dist and bin/armarium
cp deploy/armarium.example.toml armarium.toml
bin/armarium serve        # logs a setup link for the owner password
make desktop              # the desktop app for this machine (cgo on macOS)
```

## Apps

- **OPDS readers** (KOReader, Panels, Chunky, …): `/opds/v1.2/catalog` with Basic
  auth, or a token in the path for apps without it.
- **Skrivist Comics and Skrivist Books** (iPhone, iPad, Mac, Android and
  Windows): offline-first readers with progress sync; pair them from Admin.
- **PanelFlow Armarium mode:** guided panel-by-panel reading in the browser with
  progress sync.
- **CrossPoint Reader** (Xteink X4 and other e-ink readers): OPDS downloads and
  reading positions synced over the KOReader sync protocol at `/kosync`.
- **Your own tools:** a small JSON API with bearer tokens.

See [docs/clients.md](docs/clients.md). Coming from Kavita? `armarium import-kavita`
copies read progress ([docs/deploy.md](docs/deploy.md#moving-from-kavita)).

## Development

```bash
make check    # go vet, staticcheck (if installed), Go tests, svelte-check, UI tests
```

Architecture, data model and security design: [docs/design.md](docs/design.md).
The GitHub Pages website lives in `site/`; see
[docs/github-pages.md](docs/github-pages.md) to preview and publish it.
Release builds and macOS signing: [docs/releasing.md](docs/releasing.md).

## License

MIT, see [LICENSE](LICENSE).
