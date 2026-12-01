package formats

import (
	"testing"

	tu "github.com/c0ze/armarium/internal/testutil"
)

func TestEPUBParsesMetadataSpineTOCAndCover(t *testing.T) {
	p := tu.WriteEPUB(t, t.TempDir(), "b.epub", tu.EPUBOpts{
		Title:    "A Book",
		Chapters: []string{"<p>one</p>", "<p>two</p>"},
	})
	e, err := OpenEPUB(p, lim)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if e.Title != "A Book" || e.Author != "Test Author" {
		t.Fatalf("metadata: %q %q", e.Title, e.Author)
	}
	if len(e.Spine) != 2 {
		t.Fatalf("spine: %v", e.Spine)
	}
	if e.Cover < 0 || e.Manifest[e.Cover].Href != "OEBPS/images/cover.png" {
		t.Fatalf("cover: %d", e.Cover)
	}
	toc := e.TOC()
	if len(toc) != 2 || toc[1].Title != "Chapter 2" || toc[1].Chapter != 1 {
		t.Fatalf("toc: %+v", toc)
	}
	b, err := e.ReadEntry(e.Spine[0], 1<<20)
	if err != nil || len(b) == 0 {
		t.Fatalf("chapter: %v", err)
	}
	if sizes := e.ChapterSizes(); len(sizes) != 2 || sizes[0] != int64(len(b)) || sizes[1] == 0 {
		t.Fatalf("chapter sizes: %v (first chapter is %d bytes)", sizes, len(b))
	}
}

func TestResolveHrefRefusesEscapes(t *testing.T) {
	cases := map[string]bool{
		"text/ch1.xhtml":         true,
		"../images/a.png":        true, // relative to OEBPS/text: stays inside
		"../../../etc/passwd":    false,
		"/abs/path":              false,
		"https://evil.example/x": false,
		"data:image/png;base64,": false,
		"javascript:alert(1)":    false,
		"":                       false,
		"a%20b.xhtml#frag":       true,
	}
	for href, ok := range cases {
		p, got := ResolveHref("OEBPS/text", href)
		if got != ok {
			t.Errorf("%q: ok=%v (%q), want %v", href, got, p, ok)
		}
	}
	if p, _ := ResolveHref("OEBPS/text", "a%20b.xhtml#frag"); p != "OEBPS/text/a b.xhtml" {
		t.Errorf("decoded path = %q", p)
	}
}

func TestEPUBWithXML11Declaration(t *testing.T) {
	dir := t.TempDir()
	p := tu.WriteZip(t, dir, "x11.epub",
		tu.Entry{Name: "META-INF/container.xml", Data: []byte(`<?xml version="1.0"?><container><rootfiles><rootfile full-path="o.opf"/></rootfiles></container>`)},
		tu.Entry{Name: "o.opf", Data: []byte(`<?xml version="1.1"?><package><metadata><title>Eleven</title></metadata><manifest><item id="a" href="a.html" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="a"/></spine></package>`)},
		tu.Entry{Name: "a.html", Data: []byte("<p>x</p>")},
	)
	e, err := OpenEPUB(p, lim)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if e.Title != "Eleven" || len(e.Spine) != 1 {
		t.Fatalf("got %q %v", e.Title, e.Spine)
	}
}

func TestEPUBWithoutContainerFallsBackToOPF(t *testing.T) {
	p := tu.WriteZip(t, t.TempDir(), "nocontainer.epub",
		tu.Entry{Name: "mimetype", Data: []byte("application/epub+zip")},
		tu.Entry{Name: "OEBPS/content.opf", Data: []byte(`<package><metadata><title>Bilim</title></metadata><manifest><item id="a" href="a.html" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="a"/></spine></package>`)},
		tu.Entry{Name: "OEBPS/a.html", Data: []byte("<p>x</p>")},
	)
	e, err := OpenEPUB(p, lim)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if e.Title != "Bilim" || len(e.Spine) != 1 || e.Manifest[e.Spine[0]].Href != "OEBPS/a.html" {
		t.Fatalf("got %q %v", e.Title, e.Spine)
	}
}

func TestEPUBGuessesUndeclaredCoverAndRTL(t *testing.T) {
	// Like Calibre's own guide: a manifest image with id "cover", no <meta name="cover">.
	p := tu.WriteZip(t, t.TempDir(), "b.epub",
		tu.Entry{Name: "mimetype", Data: []byte("application/epub+zip")},
		tu.Entry{Name: "META-INF/container.xml", Data: []byte(`<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`)},
		tu.Entry{Name: "content.opf", Data: []byte(`<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" version="2.0"><metadata/><manifest><item href="cover.jpg" id="cover" media-type="image/jpeg"/><item href="c.xhtml" id="c" media-type="application/xhtml+xml"/></manifest><spine page-progression-direction="rtl"><itemref idref="c"/></spine></package>`)},
		tu.Entry{Name: "cover.jpg", Data: tu.PNG(4, 6, 9)},
		tu.Entry{Name: "c.xhtml", Data: []byte(`<html><body><p>x</p><img src="unlisted.png"/></body></html>`)},
		tu.Entry{Name: "unlisted.png", Data: tu.PNG(2, 2, 1)},
	)
	e, err := OpenEPUB(p, lim)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if e.Cover < 0 || e.Manifest[e.Cover].Href != "cover.jpg" || !e.RTL {
		t.Fatalf("cover %d, rtl %v", e.Cover, e.RTL)
	}
	if i, ok := e.IndexOf("unlisted.png"); !ok || e.Manifest[i].MediaType != "image/png" {
		t.Fatalf("unlisted image not indexed: %d %v", i, ok)
	}
}

func TestEPUBSkipsSVGCoverAndLeadingSlashOPF(t *testing.T) {
	p := tu.WriteZip(t, t.TempDir(), "svgcover.epub",
		tu.Entry{Name: "META-INF/container.xml", Data: []byte(`<?xml version="1.0"?><container><rootfiles><rootfile full-path="/OEBPS/content.opf"/></rootfiles></container>`)},
		tu.Entry{Name: "OEBPS/content.opf", Data: []byte(`<?xml version="1.0"?><package><metadata><title>SVG</title><meta name="cover" content="svgc"/></metadata><manifest>` +
			`<item id="svgc" href="cover.svg" media-type="image/svg+xml"/>` +
			`<item id="c" href="c.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="c"/></spine></package>`)},
		tu.Entry{Name: "OEBPS/cover.svg", Data: []byte(`<svg/>`)},
		tu.Entry{Name: "OEBPS/c.xhtml", Data: []byte(`<p>ok</p>`)},
	)
	e, err := OpenEPUB(p, lim)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if e.Cover != -1 {
		t.Fatalf("svg must not be selected as raster cover: got %d", e.Cover)
	}
	if e.Title != "SVG" || len(e.Spine) != 1 {
		t.Fatalf("leading slash OPF failed: %q %v", e.Title, e.Spine)
	}
}

func TestEPUBTOCDecodesPercentEncodedFragment(t *testing.T) {
	p := tu.WriteZip(t, t.TempDir(), "frag.epub",
		tu.Entry{Name: "META-INF/container.xml", Data: []byte(`<?xml version="1.0"?><container><rootfiles><rootfile full-path="content.opf"/></rootfiles></container>`)},
		tu.Entry{Name: "content.opf", Data: []byte(`<?xml version="1.0"?><package><metadata><title>Frag</title></metadata><manifest>` +
			`<item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>` +
			`<item id="c" href="ch1.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="c"/></spine></package>`)},
		tu.Entry{Name: "nav.xhtml", Data: []byte(`<html><body><nav epub:type="toc"><ol><li><a href="ch1.xhtml#b%C3%B6l%C3%BCm%201">Section</a></li></ol></nav></body></html>`)},
		tu.Entry{Name: "ch1.xhtml", Data: []byte(`<p id="bölüm 1">ok</p>`)},
	)
	e, err := OpenEPUB(p, lim)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	toc := e.TOC()
	if len(toc) != 1 || toc[0].Fragment != "bölüm 1" {
		t.Fatalf("toc fragment not decoded: %+v", toc)
	}
}
