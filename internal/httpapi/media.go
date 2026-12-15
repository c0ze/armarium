package httpapi

import (
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/c0ze/armarium/internal/covers"
	"github.com/c0ze/armarium/internal/formats"
	"github.com/c0ze/armarium/internal/fsutil"
	"github.com/c0ze/armarium/internal/store"
)

// filePath resolves an item to its file and re-checks that the real path (after
// symlinks) is still under the library root. Paths come only from the database.
func (s *Server) filePath(ctx context.Context, it store.Item) (string, error) {
	lib, err := s.Store.Library(ctx, it.LibraryID)
	if err != nil {
		return "", err
	}
	return s.inLibrary(ctx, it.LibraryID, filepath.Join(lib.Root, filepath.FromSlash(it.Path)))
}

// inLibrary resolves p (symlinks included) and returns its real path, or
// errNotFound when it leads outside the library's root.
func (s *Server) inLibrary(ctx context.Context, libraryID int64, p string) (string, error) {
	lib, err := s.Store.Library(ctx, libraryID)
	if err != nil {
		return "", err
	}
	root, err := filepath.EvalSymlinks(lib.Root)
	if err != nil {
		return "", errNotFound
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", errNotFound
	}
	rel, err := filepath.Rel(root, real)
	if err != nil || !fsutil.Inside(rel) {
		return "", errNotFound
	}
	return real, nil
}

func (s *Server) openComic(ctx context.Context, it store.Item) (formats.Container, func(), error) {
	if it.Format != "cbz" && it.Format != "cbr" {
		return nil, nil, errNotFound
	}
	p, err := s.filePath(ctx, it)
	if err != nil {
		return nil, nil, err
	}
	return s.comics.Get(it.ID, func() (formats.Container, error) { return formats.Open(p, it.Format, s.limits) })
}

func (s *Server) openEPUB(ctx context.Context, it store.Item) (*formats.EPUB, func(), error) {
	if it.Format != "epub" {
		return nil, nil, errNotFound
	}
	p, err := s.filePath(ctx, it)
	if err != nil {
		return nil, nil, err
	}
	return s.books.Get(it.ID, func() (*formats.EPUB, error) { return formats.OpenEPUB(p, s.limits) })
}

// getPage serves comic page n (1-based) straight from the archive entry.
func (s *Server) getPage(w http.ResponseWriter, r *http.Request) {
	it, ok := s.item(w, r)
	if !ok {
		return
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 1 {
		s.fail(w, r, errNotFound)
		return
	}
	s.servePage(w, r, it, n-1)
}

// servePage streams page idx (0-based); shared with the OPDS-PSE route.
func (s *Server) servePage(w http.ResponseWriter, r *http.Request, it store.Item, idx int) {
	// The numbering generation is part of the tag: after a reorder, the same
	// index is another image, and a cached copy must not revalidate as current.
	etag, err := s.itemETag(r.Context(), it.ID, it.MTime, fmt.Sprintf("%d-%d-p%d", it.Size, idx, store.PageOrder))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if revalidate(w, r, etag) {
		return
	}
	release, err := s.acquire(r.Context())
	if err != nil {
		s.failTagged(w, r, err)
		return
	}
	defer release()
	c, done, err := s.openComic(r.Context(), it)
	if err != nil {
		s.failTagged(w, r, err)
		return
	}
	defer done()
	rc, typ, err := c.Page(idx)
	if err != nil {
		s.failTagged(w, r, err)
		return
	}
	defer rc.Close()
	h := w.Header()
	h.Set("Content-Type", typ)
	h.Set("X-Armarium-Pages", strconv.Itoa(c.Pages()))
	io.Copy(w, rc)
}

// getPageNames lists a comic's pages in reading order by their archive entry
// names, so a client that unpacked the same file can match its own pages to
// these page numbers whatever order it sorts them in.
func (s *Server) getPageNames(w http.ResponseWriter, r *http.Request) {
	it, ok := s.item(w, r)
	if !ok {
		return
	}
	release, err := s.acquire(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer release()
	c, done, err := s.openComic(r.Context(), it)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer done()
	pages := make([]map[string]string, c.Pages())
	for i := range pages {
		pages[i] = map[string]string{"name": c.Name(i)}
	}
	writeJSON(w, http.StatusOK, map[string]any{"pages": pages})
}

// getCover serves a lazily generated thumbnail: the first page of a comic or the
// declared cover of an EPUB.
func (s *Server) getCover(w http.ResponseWriter, r *http.Request) {
	it, ok := s.item(w, r)
	if !ok {
		return
	}
	s.serveCover(w, r, it)
}

func (s *Server) serveCover(w http.ResponseWriter, r *http.Request, it store.Item) {
	var src func() (io.ReadCloser, error)
	ctx := r.Context()
	if !it.HasCover {
		s.fail(w, r, errNotFound)
		return
	}
	switch it.Format {
	case "cbz", "cbr":
		src = func() (io.ReadCloser, error) {
			c, done, err := s.openComic(ctx, it)
			if err != nil {
				return nil, err
			}
			rc, _, err := c.Page(0)
			return releasing(rc, done, err)
		}
	case "epub":
		src = func() (io.ReadCloser, error) {
			e, done, err := s.openEPUB(ctx, it)
			if err != nil {
				return nil, err
			}
			if e.Cover < 0 {
				done()
				return nil, covers.ErrNoCover
			}
			rc, err := e.Entry(e.Cover)
			return releasing(rc, done, err)
		}
	}
	version := it.MTime
	if s.calibreLibrary(ctx, it.LibraryID) {
		// Calibre keeps the cover it chose (or the user set) next to the files;
		// many books have none there, so the file's own cover is the fallback.
		// The cover must resolve inside the library, and editing it in Calibre
		// (which leaves the book file alone) makes a new thumbnail.
		cover := ""
		if p, err := s.filePath(ctx, it); err == nil {
			if c, err := s.inLibrary(ctx, it.LibraryID, filepath.Join(filepath.Dir(p), "cover.jpg")); err == nil {
				cover = c
				if st, err := os.Stat(c); err == nil {
					version = max(version, st.ModTime().Unix())
				}
			}
		}
		embedded := src
		src = func() (io.ReadCloser, error) {
			if cover != "" {
				if f, err := os.Open(cover); err == nil {
					return f, nil
				}
			}
			if embedded == nil {
				return nil, covers.ErrNoCover
			}
			return embedded()
		}
	}
	if src == nil {
		s.fail(w, r, errNotFound)
		return
	}
	// A week-long max-age once showed another database's cover under the
	// same URL; now clients revalidate the tag every time.
	etag, err := s.itemETag(ctx, it.ID, version, covers.Generation)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if revalidate(w, r, etag) {
		return
	}
	coverFail := func(err error) { s.failTagged(w, r, err) }
	release, err := s.acquire(ctx)
	if err != nil {
		coverFail(err)
		return
	}
	p, err := s.Covers.Path(it.ID, version, src)
	release()
	if err == covers.ErrNoCover {
		err = errNotFound
	}
	if err != nil {
		coverFail(err)
		return
	}
	f, err := os.Open(p)
	if err != nil {
		coverFail(err)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "image/jpeg")
	// No modification time: a copy cached before the ETag (Last-Modified only)
	// must not revalidate by date against another database's thumbnail.
	http.ServeContent(w, r, "", time.Time{}, f)
}

// itemETag tags a response made from one item's file at version. Item ids
// start from 1 again in a new database, so the tag names the database too: a
// browser's copy of another database's item 5 must not revalidate as this one.
func (s *Server) itemETag(ctx context.Context, id, version int64, rest string) (string, error) {
	db, err := s.Store.DatabaseID(ctx)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(`"%s-%d-%d-%s"`, db, id, version, rest), nil
}

// revalidate sets etag with no-cache, so clients ask every time instead of
// trusting a cached copy, and answers a matching If-None-Match with 304. It
// reports whether the response is done.
func revalidate(w http.ResponseWriter, r *http.Request, etag string) bool {
	h := w.Header()
	h.Set("ETag", etag)
	h.Set("Cache-Control", "private, no-cache")
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	return false
}

// failTagged is fail after revalidate: an error must not carry the tag.
func (s *Server) failTagged(w http.ResponseWriter, r *http.Request, err error) {
	w.Header().Del("ETag")
	s.fail(w, r, err)
}

// etagMatches reports whether an If-None-Match header names etag (weak
// comparison, as RFC 9110 asks for If-None-Match).
func etagMatches(header, etag string) bool {
	for _, t := range strings.Split(header, ",") {
		t = strings.TrimSpace(t)
		if t == "*" || strings.TrimPrefix(t, "W/") == etag {
			return true
		}
	}
	return false
}

// releasing ties a cache release to the reader's Close, so the archive stays
// open (not evicted and closed) while the entry is still being read.
func releasing(rc io.ReadCloser, done func(), err error) (io.ReadCloser, error) {
	if err != nil {
		done()
		return nil, err
	}
	return &releaseCloser{rc, done}, nil
}

type releaseCloser struct {
	io.ReadCloser
	done func()
}

func (r *releaseCloser) Close() error {
	err := r.ReadCloser.Close()
	r.done()
	return err
}

// getFile streams the original file with Range support. PDFs may be shown inline
// (?inline=1) for the browser's viewer; everything else is an attachment.
// ?format= picks another format of the same Calibre book.
func (s *Server) getFile(w http.ResponseWriter, r *http.Request) {
	it, ok := s.item(w, r)
	if !ok {
		return
	}
	if f := strings.ToLower(r.URL.Query().Get("format")); f != "" && f != it.Format {
		p, err := s.Store.ItemFile(r.Context(), it.ID, f)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		it.Path, it.Format = p, f
	}
	s.serveFile(w, r, it)
}

// calibreLibrary reports whether a library is configured as a Calibre library.
func (s *Server) calibreLibrary(ctx context.Context, libraryID int64) bool {
	lib, err := s.Store.Library(ctx, libraryID)
	if err != nil {
		return false
	}
	for _, l := range s.Cfg.Libraries {
		if l.Name == lib.Name {
			return l.Calibre
		}
	}
	return false
}

func (s *Server) serveFile(w http.ResponseWriter, r *http.Request, it store.Item) {
	p, err := s.filePath(r.Context(), it)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	f, err := os.Open(p)
	if err != nil {
		s.fail(w, r, errNotFound)
		return
	}
	defer f.Close()
	if it.Format == "epub" && r.Method == http.MethodGet && r.Header.Get("Range") == "" {
		s.linkDownload(r.Context(), f, it.ID)
	}
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Minute))
	disp := "attachment"
	if it.Format == "pdf" && r.URL.Query().Get("inline") == "1" {
		disp = "inline"
	}
	h := w.Header()
	h.Set("Content-Type", formats.MediaTypeOf(it.Format))
	h.Set("Content-Disposition", contentDisposition(disp, path.Base(it.Path)))
	h.Set("Cache-Control", "private, max-age=3600")
	http.ServeContent(w, r, "", time.Unix(it.MTime, 0), f)
}

// contentDisposition formats a Content-Disposition header and guarantees disp
// is never dropped when a file name contains control characters.
func contentDisposition(disp, name string) string {
	clean := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, name)
	if v := mime.FormatMediaType(disp, map[string]string{"filename": clean}); v != "" {
		return v
	}
	return disp
}
