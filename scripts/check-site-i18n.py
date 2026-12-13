#!/usr/bin/env python3
"""Check the project site's translations (site/locales/*.json against site/index.html).

Proves, with the Python 3 standard library only:
  * the language set is the same thirteen everywhere it is declared
    (index.html head script and picker, script.js LOCALES, the locale files);
  * every key the page uses (data-i18n, data-i18n-html, data-i18n-aria and the
    runtime keys) exists in every locale, no locale has an unused key, and no
    value is empty;
  * HTML values keep the same tags (with the same attributes), entities, line
    breaks and <code> contents as the English; plain values carry no markup;
    placeholders ({x}, %s) match;
  * no value is still in English, except the (language, key) pairs allowlisted
    below where the word is the same in that language.

Usage: python3 scripts/check-site-i18n.py [--dump-en]
"""

from __future__ import annotations

import json
import re
import sys
from collections import Counter
from html.parser import HTMLParser
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SITE = ROOT / "site"
LANGS = ["en", "ja", "tr", "es", "pt", "de", "fr", "it", "zh", "ru", "fi", "sv", "nb"]
VOID = {"br", "img", "input", "meta", "link", "hr", "wbr", "source", "use", "path", "circle",
        "rect", "line", "polyline", "ellipse", "polygon"}

# Equal to the English on purpose: the same word in that language, or the name GitHub's own
# interface uses in that language ("Issues").
SAME_AS_ENGLISH = {
    ("tr", "codeLabelTerminal"), ("es", "codeLabelTerminal"), ("pt", "codeLabelTerminal"),
    ("de", "codeLabelTerminal"), ("fr", "codeLabelTerminal"), ("sv", "codeLabelTerminal"),
    ("nb", "codeLabelTerminal"),
    ("nb", "codeLabelStart"), ("nb", "codeLabelBinaryStart"),
    ("de", "previewComics"),
    ("fr", "previewCollection"),
    ("fr", "essential1Value"), ("it", "essential1Value"),
    ("pt", "navDownload"), ("de", "navDownload"), ("it", "navDownload"),
    ("pt", "downloadEyebrow"), ("de", "downloadEyebrow"), ("it", "downloadEyebrow"),
    ("de", "downloadVersion"), ("fr", "downloadVersion"), ("sv", "downloadVersion"),
    ("pt", "footerIssues"), ("de", "footerIssues"),
}
# Words no other of the twelve languages uses; two of them in one value mean English was left behind.
ENGLISH_WORDS = {"the", "and", "your", "with", "you", "from", "this", "that", "are", "of", "is"}


class PageParser(HTMLParser):
    """Collects the English source of every i18n key, as script.js reads it."""

    def __init__(self) -> None:
        super().__init__(convert_charrefs=False)
        self.text: dict[str, str] = {}
        self.html: dict[str, str] = {}
        self.aria: dict[str, str] = {}
        self.picker: list[str] = []
        self.title = ""
        self.description = ""
        self.depth = 0
        self.capture: list[list] = []  # [key, depth, buffer, is_html]
        self.in_title = False

    def _emit(self, raw: str, text: str | None = None) -> None:
        for _, _, buf, is_html in self.capture:
            buf.append(raw if is_html else (raw if text is None else text))

    def handle_starttag(self, tag, attrs):
        a = {k: (v or "") for k, v in attrs}
        self._emit(self.get_starttag_text() or "", "")
        if tag == "title":
            self.in_title = True
        if tag == "meta" and a.get("name") == "description":
            self.description = a.get("content", "")
        if "data-lang" in a:
            self.picker.append(a["data-lang"])
        if "data-i18n-aria" in a:
            self.aria.setdefault(a["data-i18n-aria"], a.get("aria-label", ""))
        if tag in VOID:
            return
        self.depth += 1
        if "data-i18n" in a:
            self.capture.append([a["data-i18n"], self.depth, [], False])
        if "data-i18n-html" in a:
            self.capture.append([a["data-i18n-html"], self.depth, [], True])

    def handle_startendtag(self, tag, attrs):
        self._emit(self.get_starttag_text() or "", "")

    def handle_endtag(self, tag):
        if tag == "title":
            self.in_title = False
        if tag in VOID:
            return
        while self.capture and self.capture[-1][1] == self.depth:
            key, _, buf, is_html = self.capture.pop()
            (self.html if is_html else self.text).setdefault(key, "".join(buf))
        self.depth -= 1
        self._emit(f"</{tag}>", "")

    def handle_data(self, data):
        if self.in_title:
            self.title += data
        self._emit(data)

    def handle_entityref(self, name):
        self._emit(f"&{name};", {"lt": "<", "gt": ">", "amp": "&", "quot": '"'}.get(name, f"&{name};"))

    def handle_charref(self, name):
        self._emit(f"&#{name};", chr(int(name[1:], 16) if name[:1] in "xX" else int(name)))


def english() -> tuple[dict[str, str], set[str], list[str], list[str]]:
    page = (SITE / "index.html").read_text(encoding="utf-8")
    script = (SITE / "script.js").read_text(encoding="utf-8")
    p = PageParser()
    p.feed(page)
    p.close()
    en: dict[str, str] = {}
    en.update(p.text)
    en.update(p.aria)
    en.update(p.html)
    en["label"] = "EN"
    en["pageTitle"] = p.title.strip()
    en["metaDescription"] = p.description
    for key in ("copySuccess", "copyFailed"):
        m = re.search(key + r":\s*'([^']*)'", script)
        en[key] = m.group(1) if m else ""
    head = re.search(r"var supported = \[([^\]]*)\]", page)
    head_langs = re.findall(r"'([a-z]+)'", head.group(1)) if head else []
    js = re.search(r"const LOCALES = \{(.*?)\n  \};", script, re.S)
    js_langs = re.findall(r"^\s*([a-z]{2}): \{", js.group(1), re.M) if js else []
    errors = []
    for where, found in (("index.html head script", head_langs), ("index.html picker", p.picker),
                         ("script.js LOCALES", js_langs)):
        if found != LANGS:
            errors.append(f"{where} lists {found}, expected {LANGS}")
    return en, set(p.html), errors, p.picker


# A translation may wrap a brand name in <span lang="en">…</span> so CSS uppercases it the
# English way (Turkish would turn Calibre into CALİBRE). Only that span, only around plain text.
EN_SPAN = re.compile(r'<span lang="en">([^<]*)</span>')


def markup(value: str) -> tuple[Counter, Counter, Counter]:
    value = EN_SPAN.sub(r"\1", value)
    tags = Counter(re.findall(r"</?[a-zA-Z][^>]*>", value))
    entities = Counter(re.findall(r"&[#a-zA-Z0-9]+;", value))
    code = Counter(re.findall(r"<code>(.*?)</code>", value, re.S))
    return tags, entities, code


def placeholders(value: str) -> Counter:
    return Counter(re.findall(r"\{[a-zA-Z0-9_]*\}|%(?:\d+\$)?[sd@]", value))


def english_words(value: str) -> int:
    plain = re.sub(r"<code>.*?</code>|<[^>]+>|&[#a-zA-Z0-9]+;", " ", value, flags=re.S)
    return sum(1 for w in re.findall(r"[A-Za-z]+", plain) if w.lower() in ENGLISH_WORDS)


def main() -> int:
    en, html_keys, errors, _ = english()
    if "--dump-en" in sys.argv:
        print(json.dumps(en, ensure_ascii=False, indent=2))
        return 0
    for key, value in en.items():
        if not value.strip():
            errors.append(f"en: key '{key}' has no English text in the page")
    files = sorted(p.stem for p in (SITE / "locales").glob("*.json"))
    if files != sorted(LANGS[1:]):
        errors.append(f"site/locales has {files}, expected {sorted(LANGS[1:])}")
    counts = {}
    for lang in LANGS[1:]:
        path = SITE / "locales" / f"{lang}.json"
        try:
            data = json.loads(path.read_text(encoding="utf-8"))
        except (OSError, ValueError) as exc:
            errors.append(f"{lang}: cannot read {path.name}: {exc}")
            continue
        counts[lang] = len(data)
        missing = sorted(set(en) - set(data))
        extra = sorted(set(data) - set(en))
        if missing:
            errors.append(f"{lang}: missing {missing}")
        if extra:
            errors.append(f"{lang}: unused {extra}")
        for key in sorted(set(en) & set(data)):
            value, source = data[key], en[key]
            if not isinstance(value, str) or not value.strip():
                errors.append(f"{lang}.{key}: empty")
                continue
            if key in html_keys:
                for name, a, b in zip(("tags", "entities", "<code> contents"), markup(source), markup(value)):
                    if a != b:
                        errors.append(f"{lang}.{key}: {name} differ: en {dict(a)} vs {dict(b)}")
            elif re.search(r"<[a-zA-Z/]", value):
                errors.append(f"{lang}.{key}: markup in a plain-text value")
            if placeholders(source) != placeholders(value):
                errors.append(f"{lang}.{key}: placeholders differ")
            if source.count("\n") != value.count("\n"):
                errors.append(f"{lang}.{key}: line breaks differ")
            if key == "label":
                continue
            if value == source and (lang, key) not in SAME_AS_ENGLISH:
                errors.append(f"{lang}.{key}: still English: {value!r}")
            elif value != source and english_words(value) >= 2:
                errors.append(f"{lang}.{key}: looks partly English: {value[:70]!r}")
    if errors:
        print("FAIL")
        for e in errors:
            print("  " + e)
        return 1
    print(f"OK: {len(LANGS)} languages; {len(en)} keys ({len(html_keys)} with markup) in English and in "
          f"each of {len(counts)} locale files; markup, placeholders and English checked.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
