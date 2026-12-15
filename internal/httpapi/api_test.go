package httpapi

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/c0ze/armarium/internal/store"
	tu "github.com/c0ze/armarium/internal/testutil"
)

func TestBrowseLibrariesSeriesAndItem(t *testing.T) {
	e := newEnv(t)
	libs := decode[[]store.Library](t, e.do(req{path: "/api/libraries", token: e.token}))
	var comics store.Library
	for _, l := range libs {
		if l.Name == "Comics" {
			comics = l
		}
	}
	if len(libs) != 3 || comics.ID == 0 {
		t.Fatalf("libraries %+v", libs)
	}
	series := decode[page[store.Series]](t, e.do(req{path: fmt.Sprintf("/api/libraries/%d/series", comics.ID), token: e.token}))
	if series.Total != 1 || series.Items[0].Name != "Saga" || series.Items[0].Items != 2 {
		t.Fatalf("series %+v", series)
	}
	detail := decode[struct {
		Items []store.Item `json:"items"`
	}](t, e.do(req{path: fmt.Sprintf("/api/series/%d", series.Items[0].ID), token: e.token}))
	if len(detail.Items) != 2 || detail.Items[0].Title != "Saga #01" || detail.Items[1].Format != "cbr" {
		t.Fatalf("series detail %+v", detail.Items)
	}
	one := decode[struct {
		Item    store.Item    `json:"item"`
		Library store.Library `json:"library"`
	}](t, e.do(req{path: fmt.Sprintf("/api/items/%d", e.comicID), token: e.token}))
	if one.Item.Pages != 3 || one.Library.Kind != "comics" || one.Item.SeriesID == 0 {
		t.Fatalf("item %+v", one)
	}
	list := decode[page[store.Item]](t, e.do(req{path: "/api/items?q=book&sort=title", token: e.token}))
	if list.Total != 1 || list.Items[0].Source != "oreilly" {
		t.Fatalf("search %+v", list)
	}
	if w := e.do(req{path: "/api/items?sort=evil", token: e.token}); w.Code != 400 {
		t.Fatalf("bad sort: %d", w.Code)
	}
}

func TestPagesAreOneBasedAndPSEZeroBased(t *testing.T) {
	e := newEnv(t)
	for _, id := range []int64{e.comicID, e.items["Saga #02"].ID} { // cbz and cbr
		w := e.do(req{path: fmt.Sprintf("/api/items/%d/pages/2", id), token: e.token})
		if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || !bytes.Equal(w.Body.Bytes(), tu.PNG(8, 12, 20)) {
			t.Fatalf("item %d page 2: %d %s", id, w.Code, w.Header().Get("Content-Type"))
		}
		pse := e.do(req{path: fmt.Sprintf("/opds/v1.2/items/%d/pse/1", id), basic: e.token})
		if !bytes.Equal(pse.Body.Bytes(), w.Body.Bytes()) {
			t.Fatal("PSE page 1 (0-based) must equal API page 2 (1-based)")
		}
		etag := w.Header().Get("ETag")
		if w := e.do(req{path: fmt.Sprintf("/api/items/%d/pages/2", id), token: e.token, headers: map[string]string{"If-None-Match": etag}}); w.Code != 304 {
			t.Fatalf("etag revalidation: %d", w.Code)
		}
	}
}

func TestCoverFileAndRange(t *testing.T) {
	e := newEnv(t)
	for _, id := range []int64{e.comicID, e.bookID} {
		w := e.do(req{path: fmt.Sprintf("/api/items/%d/cover", id), token: e.token})
		if w.Code != 200 || w.Header().Get("Content-Type") != "image/jpeg" || w.Body.Len() == 0 {
			t.Fatalf("cover %d: %d", id, w.Code)
		}
	}
	w := e.do(req{path: fmt.Sprintf("/api/items/%d/file", e.bookID), token: e.token, headers: map[string]string{"Range": "bytes=0-3"}})
	if w.Code != 206 || w.Body.String() != "PK\x03\x04" || w.Header().Get("Content-Type") != "application/epub+zip" {
		t.Fatalf("range: %d %q", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Header().Get("Content-Disposition"), `attachment; filename=Book.epub`) {
		t.Fatalf("disposition %q", w.Header().Get("Content-Disposition"))
	}
}

func TestProgressThroughTheAPI(t *testing.T) {
	e := newEnv(t)
	path := fmt.Sprintf("/api/items/%d/progress", e.comicID)
	put := func(body string) (int, store.Progress, bool) {
		w := e.do(req{method: "PUT", path: path, body: body, token: e.token})
		out := decode[struct {
			Progress store.Progress `json:"progress"`
			Applied  bool           `json:"applied"`
		}](t, w)
		return w.Code, out.Progress, out.Applied
	}
	if _, p, _ := put(`{"page":2}`); p.Page != 2 || p.Status != "reading" {
		t.Fatalf("forward: %+v", p)
	}
	if _, p, ok := put(`{"page":1}`); ok || p.Page != 2 {
		t.Fatalf("backward write applied: %+v", p)
	}
	if _, p, _ := put(`{"status":"read"}`); p.Page != 3 || p.Status != "read" {
		t.Fatalf("mark read: %+v", p)
	}
	if _, p, _ := put(`{"status":"unread"}`); p.Page != 0 || p.Status != "unread" {
		t.Fatalf("mark unread: %+v", p)
	}
	if _, p, ok := put(`{"page":1,"reset":true}`); !ok || p.Page != 1 {
		t.Fatalf("reset: %+v", p)
	}
	for _, bad := range []string{`{"page":4}`, `{"page":-1}`, `{}`, `{"status":"done"}`, `{"pageNum":1}`, `not json`} {
		if w := e.do(req{method: "PUT", path: path, body: bad, token: e.token}); w.Code != 400 {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
}

func TestOPDSFeedsKeepTheTokenPrefixAndNeverRedirect(t *testing.T) {
	e := newEnv(t)
	base := "/opds/t/" + e.token + "/v1.2"
	cat := e.do(req{path: base + "/catalog"})
	if cat.Code != 200 || !strings.Contains(cat.Header().Get("Content-Type"), "kind=navigation") {
		t.Fatalf("catalog: %d", cat.Code)
	}
	body := cat.Body.String()
	if !strings.Contains(body, base+"/libraries/") || strings.Contains(body, `href="/opds/v1.2`) {
		t.Fatalf("links lost the token prefix:\n%s", body)
	}
	first := strings.Index(body, `rel="search"`)
	if first < 0 || !strings.Contains(body[first:first+200], "{searchTerms}") {
		t.Fatal("first search link must be the Atom template")
	}
	for _, p := range []string{"/opds", "/opds/v1.2", "/opds/v1.2/catalog", "/opds/v1.2/recent", "/opds/v1.2/search?q=saga", "/opds/v1.2/opensearch.xml"} {
		if w := e.do(req{path: p, basic: e.token}); w.Code != 200 {
			t.Errorf("%s: %d (strict clients refuse redirects)", p, w.Code)
		}
	}
	search := e.do(req{path: base + "/search?q=saga"}).Body.String()
	for _, want := range []string{`pse:count="3"`, `type="application/vnd.comicbook+zip"`, `type="application/vnd.comicbook-rar"`,
		`rel="http://opds-spec.org/image/thumbnail"`, base + "/items/"} {
		if !strings.Contains(search, want) {
			t.Errorf("search feed missing %s", want)
		}
	}
	books := e.do(req{path: base + "/search?q=book"}).Body.String()
	if !strings.Contains(books, `type="application/epub+zip"`) || strings.Contains(books, "opds-pse/stream") {
		t.Fatal("epub entry wrong")
	}
}

func TestUIFallbackWithoutBuild(t *testing.T) {
	e := newEnv(t)
	if w := e.do(req{path: "/library/1"}); w.Code != 503 {
		t.Fatalf("unbuilt UI: %d", w.Code)
	}
	if w := e.do(req{path: "/api/nope", token: e.token}); w.Code != 404 || !strings.Contains(w.Body.String(), "error") {
		t.Fatalf("unknown api path: %d", w.Code)
	}
	if w := e.do(req{path: "/kosync/nope", token: e.token}); w.Code != 404 || !strings.Contains(w.Body.String(), "error") {
		t.Fatalf("unknown kosync path: %d", w.Code)
	}
}

func TestPostScanRejectsUnknownLibraryAndControlCharDisposition(t *testing.T) {
	e := newEnv(t)
	e.login()
	if w := e.do(req{method: "POST", path: "/api/scan", body: `{"library":"Nope"}`, cookie: true, origin: "https://armarium.test"}); w.Code != http.StatusBadRequest {
		t.Fatalf("unknown library scan: %d %s", w.Code, w.Body)
	}
	got := contentDisposition("attachment", "bad\r\nname.epub")
	if !strings.HasPrefix(got, "attachment") || strings.ContainsAny(got, "\r\n") {
		t.Fatalf("bad content-disposition: %q", got)
	}
}

func TestPageNamesAndNumbering(t *testing.T) {
	e := newEnv(t)
	w := e.do(req{path: fmt.Sprintf("/api/items/%d/pages", e.comicID), token: e.token})
	got := decode[struct {
		Pages []struct {
			Name string `json:"name"`
		} `json:"pages"`
	}](t, w)
	var names []string
	for _, p := range got.Pages {
		names = append(names, p.Name)
	}
	if strings.Join(names, ",") != "01.png,02.png,03.jpg" {
		t.Fatalf("names %v", names)
	}
	if w := e.do(req{path: fmt.Sprintf("/api/items/%d/pages", e.bookID), token: e.token}); w.Code != http.StatusNotFound {
		t.Fatalf("EPUB page list: %d", w.Code)
	}
	if w := e.do(req{path: fmt.Sprintf("/api/items/%d/pages", e.comicID)}); w.Code != http.StatusUnauthorized {
		t.Fatalf("page list without a token: %d", w.Code)
	}
	item := func(id int64) map[string]any {
		return decode[map[string]map[string]any](t, e.do(req{path: fmt.Sprintf("/api/items/%d", id), token: e.token}))["item"]
	}
	if item(e.comicID)["pageOrder"] != float64(2) {
		t.Fatalf("comic pageOrder: %v", item(e.comicID)["pageOrder"])
	}
	if _, ok := item(e.bookID)["pageOrder"]; ok {
		t.Fatal("an EPUB has no page numbering to report")
	}
	// A cached page of another numbering must not be revalidated as current.
	if etag := e.do(req{path: fmt.Sprintf("/api/items/%d/pages/1", e.comicID), token: e.token}).Header().Get("ETag"); !strings.HasSuffix(etag, `-p2"`) {
		t.Fatalf("page ETag %q lacks the numbering generation", etag)
	}
}

func calibreCover(t *testing.T, e *env) (store.Item, string) {
	t.Helper()
	it := e.items["Infection"]
	root := e.srv.Cfg.Libraries[2].Root
	return it, filepath.Join(filepath.Dir(filepath.Join(root, filepath.FromSlash(it.Path))), "cover.jpg")
}

func TestCalibreCoverMustStayInTheLibrary(t *testing.T) {
	e := newEnv(t)
	it, cover := calibreCover(t, e)
	outside := filepath.Join(t.TempDir(), "elsewhere.png")
	os.WriteFile(outside, tu.PNG(40, 60, 90), 0o644)
	os.Remove(cover)
	if err := os.Symlink(outside, cover); err != nil {
		t.Fatal(err)
	}
	if _, err := e.srv.inLibrary(context.Background(), it.LibraryID, cover); err != errNotFound {
		t.Fatalf("a cover.jpg pointing outside the library: %v", err)
	}
}

func TestCalibreCoverEditsRefreshTheThumbnail(t *testing.T) {
	e := newEnv(t)
	it, cover := calibreCover(t, e)
	path := fmt.Sprintf("/api/items/%d/cover", it.ID)
	before := e.do(req{path: path, token: e.token}).Body.Bytes()
	os.WriteFile(cover, tu.PNG(40, 60, 30), 0o644)
	later := time.Now().Add(time.Hour)
	os.Chtimes(cover, later, later)
	if after := e.do(req{path: path, token: e.token}).Body.Bytes(); bytes.Equal(before, after) {
		t.Fatal("a cover edited in Calibre still shows the old thumbnail")
	}
}

// Covers revalidate on an ETag that names the database: a reinstall numbers
// items from 1 again, and a browser kept another book's cover under the URL.
func TestCoverETagNamesTheDatabase(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	path := fmt.Sprintf("/api/items/%d/cover", e.comicID)
	w := e.do(req{path: path, token: e.token})
	etag := w.Header().Get("ETag")
	if w.Code != 200 || etag == "" || w.Header().Get("Cache-Control") != "private, no-cache" {
		t.Fatalf("cover: %d etag %q cache %q", w.Code, etag, w.Header().Get("Cache-Control"))
	}
	if again := e.do(req{path: path, token: e.token}).Header().Get("ETag"); again != etag {
		t.Fatalf("etag changed between requests: %s then %s", etag, again)
	}
	// A restart: a new Server over the same database, opened again.
	st, err := store.Open(filepath.Join(e.srv.Cfg.DataDir, "armarium.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	restarted := New(e.srv.Cfg, st, nil, e.srv.Covers, nil, e.srv.Log)
	t.Cleanup(restarted.Close)
	e2 := &env{t: t, srv: restarted, h: restarted.Handler(), token: e.token}
	if w := e2.do(req{path: path, token: e.token}); w.Code != 200 || w.Header().Get("ETag") != etag {
		t.Fatalf("after a restart: %d etag %s, want %s", w.Code, w.Header().Get("ETag"), etag)
	}
	// The browser's copy: 304 without opening the archive or making a thumbnail.
	os.RemoveAll(e.srv.Covers.Dir)
	w = e.do(req{path: path, token: e.token, headers: map[string]string{"If-None-Match": etag}})
	if w.Code != 304 || w.Body.Len() != 0 || w.Header().Get("ETag") != etag {
		t.Fatalf("revalidation: %d etag %q body %d", w.Code, w.Header().Get("ETag"), w.Body.Len())
	}
	if thumbs, _ := filepath.Glob(filepath.Join(e.srv.Covers.Dir, "*")); len(thumbs) != 0 {
		t.Fatalf("a 304 made thumbnails: %v", thumbs)
	}
	// A copy cached before the ETag has only a date, and dates don't vouch.
	w = e.do(req{path: path, token: e.token, headers: map[string]string{"If-Modified-Since": time.Now().Add(time.Hour).UTC().Format(http.TimeFormat)}})
	if w.Code != 200 || w.Body.Len() == 0 {
		t.Fatalf("If-Modified-Since alone: %d", w.Code)
	}
	// Another database: same item id, same mtime, another tag, and the old one
	// no longer matches.
	if err := e.srv.Store.SetMeta(ctx, "database_id", "0123456789abcdef"); err != nil {
		t.Fatal(err)
	}
	w = e.do(req{path: path, token: e.token, headers: map[string]string{"If-None-Match": etag}})
	if w.Code != 200 || w.Header().Get("ETag") == etag || w.Body.Len() == 0 {
		t.Fatalf("new database: %d etag %q", w.Code, w.Header().Get("ETag"))
	}
	if !strings.HasPrefix(w.Header().Get("ETag"), `"0123456789abcdef-`) {
		t.Fatalf("etag %q does not name the database", w.Header().Get("ETag"))
	}
	if other := newEnv(t); other.comicID == e.comicID {
		w := other.do(req{path: path, token: other.token})
		if w.Header().Get("ETag") == etag {
			t.Fatal("a second database gave the same item the same etag")
		}
	}
}

func TestCoverErrorsAreNotCached(t *testing.T) {
	e := newEnv(t)
	// No cover at all, and a cover that fails after the tag was set: the
	// book's file is gone since the scan.
	book := e.items["Book"]
	os.Remove(filepath.Join(e.srv.Cfg.Libraries[1].Root, filepath.FromSlash(book.Path)))
	for _, id := range []int64{e.items["Mobi Only"].ID, book.ID} {
		w := e.do(req{path: fmt.Sprintf("/api/items/%d/cover", id), token: e.token})
		if w.Code != 404 || strings.Contains(w.Header().Get("Cache-Control"), "max-age") || w.Header().Get("ETag") != "" {
			t.Fatalf("cover %d: %d cache %q etag %q", id, w.Code, w.Header().Get("Cache-Control"), w.Header().Get("ETag"))
		}
	}
}

// revalidates checks a response tagged by revalidate: no-cache, a tag that
// changes with the database, a 304 that needs no file (file is removed for
// it), and an error with neither tag nor max-age.
func revalidates(t *testing.T, e *env, path, file string) {
	t.Helper()
	w := e.do(req{path: path, token: e.token})
	etag := w.Header().Get("ETag")
	if w.Code != 200 || etag == "" || w.Header().Get("Cache-Control") != "private, no-cache" {
		t.Fatalf("%s: %d etag %q cache %q", path, w.Code, etag, w.Header().Get("Cache-Control"))
	}
	// Another database: same item id and file, another tag, and the old one
	// no longer matches.
	if err := e.srv.Store.SetMeta(context.Background(), "database_id", "0123456789abcdef"); err != nil {
		t.Fatal(err)
	}
	w = e.do(req{path: path, token: e.token, headers: map[string]string{"If-None-Match": etag}})
	if w.Code != 200 || w.Header().Get("ETag") == etag || !strings.HasPrefix(w.Header().Get("ETag"), `"0123456789abcdef-`) {
		t.Fatalf("%s in a new database: %d etag %q, was %q", path, w.Code, w.Header().Get("ETag"), etag)
	}
	etag = w.Header().Get("ETag")
	e.srv.Close() // Windows can't remove a file the archive cache holds open
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	w = e.do(req{path: path, token: e.token, headers: map[string]string{"If-None-Match": etag}})
	if w.Code != 304 || w.Body.Len() != 0 || w.Header().Get("ETag") != etag {
		t.Fatalf("%s revalidation: %d etag %q body %d", path, w.Code, w.Header().Get("ETag"), w.Body.Len())
	}
	w = e.do(req{path: path, token: e.token})
	if w.Code != 404 || strings.Contains(w.Header().Get("Cache-Control"), "max-age") || w.Header().Get("ETag") != "" {
		t.Fatalf("%s without its file: %d cache %q etag %q", path, w.Code, w.Header().Get("Cache-Control"), w.Header().Get("ETag"))
	}
}

func itemFile(e *env, lib int, title string) string {
	return filepath.Join(e.srv.Cfg.Libraries[lib].Root, filepath.FromSlash(e.items[title].Path))
}

func TestPagesRevalidate(t *testing.T) {
	e := newEnv(t)
	revalidates(t, e, fmt.Sprintf("/api/items/%d/pages/1", e.comicID), itemFile(e, 0, "Saga #01"))
}

func TestChaptersRevalidate(t *testing.T) {
	e := newEnv(t)
	revalidates(t, e, fmt.Sprintf("/read/%d/chapter/0", e.bookID), itemFile(e, 1, "Book"))
}

func TestResourcesRevalidate(t *testing.T) {
	e := newEnv(t)
	revalidates(t, e, fmt.Sprintf("/read/%d/res/1", e.bookID), itemFile(e, 1, "Book"))
}
