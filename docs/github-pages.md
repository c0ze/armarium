# Project website

The public project site is **https://armarium.skriv.ist/** (GitHub Pages with a custom
domain; https://c0ze.github.io/armarium/ redirects there). Its source is in
`site/`, separate from the embedded application UI in `web/`.

It is plain HTML, CSS, and a small JavaScript enhancement for installation tabs,
copy buttons, the light/dark theme and the language picker. The English text is
in `site/index.html`; the twelve translations (`ja tr es pt de fr it zh ru fi sv
nb`, the same as the Skrivist sites) are `site/locales/<code>.json`, fetched by
relative URL. `?lang=<code>&theme=auto|light|dark` sets both, as on the Skrivist
sites. After changing any English text, update every locale and run
`python3 scripts/check-site-i18n.py` (CI runs it too) and `python3 scripts/check-site.py`
(download links, version label, store prices, theme contrast). There is no build step,
package installation, analytics, or third-party runtime request. Playfair
Display, Lato and IBM Plex Mono are self-hosted under their OFL licences in
`site/assets/fonts/`. The cupboard and every other illustration are original
inline SVG or CSS. The design is described under "Project website" in
`DESIGN.md`.

## Preview

From the repository root:

```sh
python3 -m http.server 8594 --bind 127.0.0.1
```

Open `http://127.0.0.1:8594/site/`. Check desktop and narrow phone layouts in
both themes (`?theme=dark`, `?theme=light`), installation tabs (including
keyboard arrows), copy buttons, and the OPDS disclosure. With JavaScript disabled, all three installation methods remain visible.

## Publish

GitHub Pages uses **GitHub Actions** as its publishing source. The
`.github/workflows/pages.yml` workflow uploads only `site/` and publishes it to
the `github-pages` environment. It runs when changes to `site/` or that workflow
reach `main`, when a release is published, and when started manually from
Actions. No application build is required. The `github-pages` environment
deploys only from `main`, and a release event runs at the release's tag, so on a
published release the workflow only starts itself again on `main`
(`gh workflow run pages.yml --ref main`) and that run deploys. A release whose
tag is older than this workflow file starts nothing: run it by hand.

The Download buttons in `site/index.html` point at the release page
(`releases/latest`) and carry the asset name in `data-asset`, with `{v}` for the
version. Before uploading, the workflow asks GitHub for the latest published
release and rewrites each of those links to that release's file, and the
`data-release-version` label to its tag. A local preview therefore shows the
release page links and the version written in the source. If an asset is renamed
in a release, update its `data-asset`; the workflow fails rather than publish
fewer than five download links. For the same reason, publish a release before a
site change that links files only that release has reaches `main`.

The custom domain is set in the repository's Pages settings (no `CNAME` file is
needed with Actions publishing). DNS: a `CNAME` record `armarium` →
`c0ze.github.io` in the `skriv.ist` Cloudflare zone, DNS only (not proxied), so
GitHub can issue the HTTPS certificate.

Keep the site’s setup commands, formats, and pairing instructions aligned with
`docs/deploy.md`, `docs/clients.md`, and `deploy/armarium.example.toml`. In
particular, distinguish local progress in downloaded OPDS titles from server
progress through Armarium’s web UI, page streaming, and Comics Armarium mode.

The CSS, script, font, and favicon use relative URLs so the project path
`/armarium/` works without rewriting. If the site moves, also update the canonical
and Open Graph URLs in `site/index.html`, the README link, and this document.
