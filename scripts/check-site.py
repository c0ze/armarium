#!/usr/bin/env python3
"""Static checks for Armarium's marketing site (site/).

Zero external dependencies (Python 3 stdlib only).
"""

from __future__ import annotations

import json
import os
import re
import shutil
import subprocess
import sys
from html.parser import HTMLParser
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SITE_DIR = ROOT / "site"
INDEX_HTML = SITE_DIR / "index.html"
STYLES_CSS = SITE_DIR / "styles.css"
SCRIPT_JS = SITE_DIR / "script.js"
LOCALES_DIR = SITE_DIR / "locales"

EXPECTED_LOCALES = ["ja", "tr", "es", "pt", "de", "fr", "it", "zh", "ru", "fi", "sv", "nb"]
RUNTIME_KEYS = ["label", "pageTitle", "metaDescription", "copySuccess", "copyFailed"]
ALLOWED_INLINE_TAGS = {"br", "code", "strong", "em", "a", "span", "small"}
VOID_HTML_TAGS = {
    "area", "base", "br", "col", "embed", "hr", "img", "input",
    "link", "meta", "param", "source", "track", "wbr",
}
SVG_VOID_TAGS = {"circle", "ellipse", "line", "path", "polygon", "polyline", "rect", "use"}


class TagBalanceParser(HTMLParser):
    def __init__(self) -> None:
        super().__init__(convert_charrefs=False)
        self.stack: list[tuple[str, int]] = []
        self.errors: list[str] = []
        self.i18n_plain: dict[str, str] = {}
        self.i18n_html: dict[str, str] = {}
        self.i18n_aria: dict[str, str] = {}
        self._capture_html: list[tuple[str, int, list[str]]] = []
        self._in_i18n_html_depth = 0
        self.wrapped_protected: list[str] = []

    def handle_starttag(self, tag: str, attrs: list[tuple[str, str | None]]) -> None:
        t = tag.lower()
        attr_map = {k.lower(): (v or "") for k, v in attrs}
        line = self.getpos()[0]

        if self._in_i18n_html_depth > 0:
            if "data-asset" in attr_map or "data-release-version" in attr_map:
                self.wrapped_protected.append(f"line {line}: <{t}> wrapped inside data-i18n-html")

        for _, _, buf in self._capture_html:
            buf.append(self.get_starttag_text() or "")

        if "data-i18n" in attr_map:
            self.i18n_plain.setdefault(attr_map["data-i18n"], "")
        if "data-i18n-aria" in attr_map:
            self.i18n_aria.setdefault(attr_map["data-i18n-aria"], attr_map.get("aria-label", ""))

        is_html_key = "data-i18n-html" in attr_map
        if t not in VOID_HTML_TAGS and t not in SVG_VOID_TAGS:
            self.stack.append((t, line))
            if is_html_key:
                self._in_i18n_html_depth += 1
                self._capture_html.append((attr_map["data-i18n-html"], len(self.stack), []))
        elif is_html_key:
            self.errors.append(f"line {line}: data-i18n-html on void tag <{t}>")

    def handle_startendtag(self, tag: str, attrs: list[tuple[str, str | None]]) -> None:
        for _, _, buf in self._capture_html:
            buf.append(self.get_starttag_text() or "")

    def handle_data(self, data: str) -> None:
        for _, _, buf in self._capture_html:
            buf.append(data)

    def handle_entityref(self, name: str) -> None:
        for _, _, buf in self._capture_html:
            buf.append(f"&{name};")

    def handle_charref(self, name: str) -> None:
        for _, _, buf in self._capture_html:
            buf.append(f"&#{name};")

    def handle_endtag(self, tag: str) -> None:
        t = tag.lower()
        if t in VOID_HTML_TAGS or t in SVG_VOID_TAGS:
            return
        line = self.getpos()[0]
        if not self.stack:
            self.errors.append(f"line {line}: unexpected closing </{t}>")
            return

        closing_depth = len(self.stack)
        if self._capture_html and self._capture_html[-1][1] == closing_depth:
            key, _, buf = self._capture_html.pop()
            self._in_i18n_html_depth -= 1
            self.i18n_html.setdefault(key, "".join(buf))
        else:
            for _, _, buf in self._capture_html:
                buf.append(f"</{t}>")

        open_tag, open_line = self.stack.pop()
        if open_tag != t:
            self.errors.append(
                f"line {line}: closing </{t}> does not match <{open_tag}> from line {open_line}"
            )


class InlineHTMLValidator(HTMLParser):
    def __init__(self) -> None:
        super().__init__(convert_charrefs=False)
        self.errors: list[str] = []
        self.hrefs: list[str] = []
        self.stack: list[str] = []

    def handle_starttag(self, tag: str, attrs: list[tuple[str, str | None]]) -> None:
        t = tag.lower()
        if t not in ALLOWED_INLINE_TAGS:
            self.errors.append(f"disallowed tag <{t}>")
        for k, v in attrs:
            kl = k.lower()
            val = (v or "").strip()
            if kl.startswith("on"):
                self.errors.append(f"disallowed event attribute {kl}")
            if "javascript:" in val.lower():
                self.errors.append(f"disallowed javascript: URI in {kl}")
            if t == "a" and kl == "href":
                self.hrefs.append(val)
            elif kl not in ("href", "class") and not (t == "span" and kl == "lang" and val == "en"):
                self.errors.append(f"unexpected attribute {kl} on <{t}>")
        if t != "br":
            self.stack.append(t)

    def handle_startendtag(self, tag: str, attrs: list[tuple[str, str | None]]) -> None:
        t = tag.lower()
        if t not in ALLOWED_INLINE_TAGS:
            self.errors.append(f"disallowed tag <{t}/>")

    def handle_endtag(self, tag: str) -> None:
        t = tag.lower()
        if t == "br":
            return
        if not self.stack or self.stack[-1] != t:
            self.errors.append(f"unbalanced closing </{t}>")
            return
        self.stack.pop()


def validate_inline_html(value: str) -> tuple[list[str], list[str]]:
    parser = InlineHTMLValidator()
    parser.feed(value)
    parser.close()
    errors = list(parser.errors)
    if parser.stack:
        errors.append(f"unclosed tags: {parser.stack}")
    if "<script" in value.lower():
        errors.append("contains <script")
    return errors, parser.hrefs


def hex_to_lum(hex_color: str) -> float:
    h = hex_color.strip().lstrip("#")
    if len(h) == 3:
        h = "".join(c * 2 for c in h)
    rgb = [int(h[i : i + 2], 16) / 255.0 for i in (0, 2, 4)]
    lin = [c / 12.92 if c <= 0.03928 else ((c + 0.055) / 1.055) ** 2.4 for c in rgb]
    return 0.2126 * lin[0] + 0.7152 * lin[1] + 0.0722 * lin[2]


def contrast_ratio(fg: str, bg: str) -> float:
    l1, l2 = hex_to_lum(fg), hex_to_lum(bg)
    return (max(l1, l2) + 0.05) / (min(l1, l2) + 0.05)


def extract_css_vars(block: str) -> dict[str, str]:
    return {
        m.group(1): m.group(2).strip()
        for m in re.finditer(r"(--[a-z0-9-]+)\s*:\s*([^;]+);", block)
    }


def extract_block(css: str, selector_pattern: str) -> str | None:
    m = re.search(selector_pattern, css)
    if not m:
        return None
    start = m.end()
    depth = 1
    i = start
    while i < len(css) and depth > 0:
        if css[i] == "{":
            depth += 1
        elif css[i] == "}":
            depth -= 1
        i += 1
    return css[start : i - 1]


def check_html() -> tuple[list[str], set[str], dict[str, str]]:
    errors: list[str] = []
    src = INDEX_HTML.read_text(encoding="utf-8")

    parser = TagBalanceParser()
    parser.feed(src)
    parser.close()
    errors.extend(parser.errors)
    if parser.stack:
        errors.append(f"Unclosed HTML tags: {parser.stack}")
    errors.extend(parser.wrapped_protected)

    # Exact regexes from .github/workflows/pages.yml
    asset_matches = re.findall(r'href="[^"]*" data-asset="([^"]+)"', src)
    version_matches = re.findall(r"(<span data-release-version>)[^<]*", src)
    if len(asset_matches) != 5:
        errors.append(f"Expected 5 pages.yml data-asset links, found {len(asset_matches)}: {asset_matches}")
    if len(version_matches) < 1:
        errors.append("Missing <span data-release-version> tag required by pages.yml")

    # Pricing check: the store prices (Books US$4.99, Comics US$7.99); no older US$3 or US$3.99
    if re.search(r"US\$3(\.99)?\b", src):
        errors.append("Found stale US$3 or US$3.99 pricing in site/index.html")
    if "US$4.99" not in src or "US$7.99" not in src:
        errors.append("Missing updated US$4.99 / US$7.99 companion app pricing in site/index.html")

    # Verify outbound family links exist
    if src.count("data-reader") < 2:
        errors.append("Expected at least 2 data-reader links (Books & Comics)")
    if "data-site" not in src or "https://skriv.ist/" not in src:
        errors.append("Expected a data-site link back to https://skriv.ist/")

    all_keys = set(RUNTIME_KEYS) | set(parser.i18n_plain) | set(parser.i18n_html) | set(parser.i18n_aria)
    return errors, all_keys, parser.i18n_html


def check_locales(expected_keys: set[str], en_html: dict[str, str]) -> list[str]:
    errors: list[str] = []
    en_hrefs: dict[str, list[str]] = {}
    for key, val in en_html.items():
        inline_errs, hrefs = validate_inline_html(val)
        if inline_errs:
            errors.append(f"en HTML key '{key}': {'; '.join(inline_errs)}")
        en_hrefs[key] = sorted(hrefs)

    if not LOCALES_DIR.is_dir():
        return [f"Missing locales directory: {LOCALES_DIR}"]

    found_files = sorted(p.stem for p in LOCALES_DIR.glob("*.json"))
    if set(found_files) != set(EXPECTED_LOCALES):
        errors.append(f"Locale file mismatch: expected {sorted(EXPECTED_LOCALES)}, found {found_files}")

    for loc in EXPECTED_LOCALES:
        path = LOCALES_DIR / f"{loc}.json"
        if not path.is_file():
            errors.append(f"Missing locale file: {path}")
            continue
        try:
            data = json.loads(path.read_text(encoding="utf-8"))
        except Exception as exc:
            errors.append(f"{loc}.json invalid JSON: {exc}")
            continue
        if not isinstance(data, dict):
            errors.append(f"{loc}.json top-level value must be an object")
            continue

        keys = set(data.keys())
        missing = sorted(expected_keys - keys)
        extra = sorted(keys - expected_keys)
        if missing:
            errors.append(f"{loc}.json missing {len(missing)} key(s): {missing[:8]}")
        if extra:
            errors.append(f"{loc}.json has {len(extra)} extra/unused key(s): {extra[:8]}")

        for k, v in data.items():
            if not isinstance(v, str) or not v.strip():
                errors.append(f"{loc}.json key '{k}' is empty or non-string")
                continue
            if re.search(r"US\$3(\.99)?\b", v):
                errors.append(f"{loc}.json key '{k}' contains stale US$3 pricing")
            if k in en_html:
                inline_errs, hrefs = validate_inline_html(v)
                if inline_errs:
                    errors.append(f"{loc}.json HTML key '{k}': {'; '.join(inline_errs)}")
                if sorted(hrefs) != en_hrefs[k]:
                    errors.append(
                        f"{loc}.json HTML key '{k}' href mismatch: expected {en_hrefs[k]}, got {sorted(hrefs)}"
                    )

        if data.get("readerBooksPricing") and "US$4.99" not in data["readerBooksPricing"]:
            errors.append(f"{loc}.json readerBooksPricing missing US$4.99")
        if data.get("readerComicsPricing") and "US$7.99" not in data["readerComicsPricing"]:
            errors.append(f"{loc}.json readerComicsPricing missing US$7.99")

    return errors


def check_css() -> tuple[list[str], dict[str, float]]:
    """Night is the default palette (:root); an explicit light theme and a light system preference
    turn it to parchment, and those two blocks must stay identical."""
    errors: list[str] = []
    css = STYLES_CSS.read_text(encoding="utf-8")

    night_block = extract_block(css, r":root\s*\{")
    light_block = extract_block(css, r':root\[data-theme="light"\]\s*\{')
    media_block = extract_block(css, r"@media\s*\(prefers-color-scheme:\s*light\)\s*\{")
    os_light_block = extract_block(media_block, r':root:not\(\[data-theme="dark"\]\)\s*\{') if media_block else None

    if not night_block:
        return ["Missing :root block in styles.css"], {}
    if not light_block:
        return ['Missing :root[data-theme="light"] block in styles.css'], {}
    if not os_light_block:
        return ['Missing @media (prefers-color-scheme: light) { :root:not([data-theme="dark"]) } block'], {}

    night_vars = extract_css_vars(night_block)
    light_overrides = extract_css_vars(light_block)
    os_light_vars = extract_css_vars(os_light_block)

    if light_overrides != os_light_vars:
        diff_keys = sorted(set(light_overrides) ^ set(os_light_vars))
        val_diffs = [k for k in set(light_overrides) & set(os_light_vars) if light_overrides[k] != os_light_vars[k]]
        errors.append(
            f"Forced-light and OS-light CSS custom properties diverge (keys={diff_keys}, values={val_diffs})"
        )

    unknown_in_light = sorted(k for k in light_overrides if k not in night_vars)
    if unknown_in_light:
        errors.append(f"Light theme sets custom properties the default palette lacks: {unknown_in_light}")

    # Text on the surfaces it is set on, inline code and the closing night band included.
    pairs = [
        ("--ink", "--paper"),
        ("--ink-2", "--paper"),
        ("--muted", "--paper"),
        ("--brass", "--paper"),
        ("--ink", "--band"),
        ("--ink-2", "--band"),
        ("--muted", "--band"),
        ("--ink", "--card"),
        ("--ink-2", "--card"),
        ("--brass", "--card"),
        ("--ink-2", "--code-inline-bg"),
        ("--muted", "--code-inline-bg"),
        ("--brass", "--band"),
        ("--night-ink", "--night"),
        ("--night-ink-2", "--night"),
        ("--night-muted", "--night"),
        ("--night-brass", "--night"),
        ("--on-brass", "--brass-fill"),
        ("--on-brass", "--brass-fill-hover"),
        ("--cream", "--books-fill"),
        ("--cream-warm", "--comics-fill"),
        ("--parchment-ink", "--catalogue-band"),
        ("--parchment-ink-2", "--catalogue-band"),
        ("--parchment-muted", "--catalogue-band"),
        ("--parchment-brass", "--catalogue-band"),
        ("--parchment-ink", "--catalogue-card"),
        ("--parchment-ink-2", "--catalogue-card"),
        ("--parchment-brass", "--catalogue-card"),
        ("--parchment-ink-2", "--parchment-code"),
        ("--catalogue-mark", "--catalogue-card"),
        ("--term-ink", "--term-bg"),
        ("--term-comment", "--term-bg"),
        ("--term-comment", "--term-bar"),
    ]

    min_ratios: dict[str, float] = {}
    for theme_name, palette in (("night", night_vars), ("light", {**night_vars, **light_overrides})):
        worst = 99.0
        for fg_var, bg_var in pairs:
            fg = palette.get(fg_var, "")
            bg = palette.get(bg_var, "")
            if not (fg.startswith("#") and bg.startswith("#")):
                errors.append(f"{theme_name}: non-hex pair {fg_var}={fg!r} on {bg_var}={bg!r}")
                continue
            ratio = contrast_ratio(fg, bg)
            worst = min(worst, ratio)
            if ratio < 4.5:
                errors.append(
                    f"{theme_name} WCAG AA fail: {fg_var} ({fg}) on {bg_var} ({bg}) = {ratio:.2f}:1 (< 4.5)"
                )
        min_ratios[theme_name] = worst

    return errors, min_ratios


def check_js() -> list[str]:
    node = shutil.which("node")
    if not node:
        fallback = Path.home() / ".local/share/mise/installs/node/24.22.1/bin/node"
        if fallback.is_file():
            node = str(fallback)
    if not node:
        return ["node binary not found in PATH"]
    res = subprocess.run([node, "--check", str(SCRIPT_JS)], capture_output=True, text=True)
    if res.returncode != 0:
        return [f"node --check site/script.js failed: {res.stderr.strip() or res.stdout.strip()}"]
    return []


def main() -> int:
    all_errors: list[str] = []

    html_errors, expected_keys, en_html = check_html()
    all_errors.extend(html_errors)

    locale_errors = check_locales(expected_keys, en_html)
    all_errors.extend(locale_errors)

    css_errors, min_ratios = check_css()
    all_errors.extend(css_errors)

    js_errors = check_js()
    all_errors.extend(js_errors)

    if all_errors:
        print("FAIL:")
        for err in all_errors:
            print(f"  - {err}")
        return 1

    print(
        "OK: site/index.html balanced (5 data-asset links, version label intact, updated pricing); "
        f"{len(EXPECTED_LOCALES)} locales x {len(expected_keys)} keys verified "
        f"({len(en_html)} HTML keys href/tag-checked); "
        f"CSS night/light/OS-light synced (min contrast night={min_ratios['night']:.2f}:1, light={min_ratios['light']:.2f}:1); "
        "node --check site/script.js passed."
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
