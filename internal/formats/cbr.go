package formats

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"math"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/nwaples/rardecode/v2"
)

// maxRarDict caps the decoder dictionary. RAR5 lets an archive ask for up to
// 64 GiB; comics use 4–32 MiB (WinRAR's RAR5 default is 32 MiB), and the NAS
// container has 256 MiB in total.
const maxRarDict = 32 << 20

// maxLiveSolid bounds the solid-archive decoders kept open across all
// containers: each holds a dictionary of up to maxRarDict, and the comics cache
// keeps several archives open. The least recently used closes first; its comic
// starts over if it is read again.
const maxLiveSolid = 2

var solid struct {
	sync.Mutex
	live []*rarContainer // least recently used first
}

// keepSeq records c, which holds c.mu and an open sequential reader, as the
// most recent solid decoder. Closing the ones beyond the cap waits for trimSeqs.
func keepSeq(c *rarContainer) {
	solid.Lock()
	solid.live = append(slices.DeleteFunc(solid.live, func(o *rarContainer) bool { return o == c }), c)
	solid.Unlock()
}

// trimSeqs closes the least recently used solid decoders beyond the cap. It runs
// after every read, with no container lock held. A container still reading is
// skipped; the read that finishes last trims what is left, so once reads are
// done no more than maxLiveSolid decoders stay open.
func trimSeqs() {
	solid.Lock()
	live := slices.Clone(solid.live)
	solid.Unlock()
	excess := len(live) - maxLiveSolid
	for _, o := range live {
		if excess <= 0 {
			return
		}
		if !o.mu.TryLock() { // reading now
			continue
		}
		if o.seq != nil {
			o.closeSeq()
			excess--
		}
		o.mu.Unlock()
	}
}

func forgetSeq(c *rarContainer) {
	solid.Lock()
	solid.live = slices.DeleteFunc(solid.live, func(o *rarContainer) bool { return o == c })
	solid.Unlock()
}

// rarContainer uses rardecode's RarFS, which indexes file header offsets once so
// page N seeks straight to its entry in non-solid archives. Entries of a solid
// archive (all but the first) are read with a sequential reader instead.
type rarContainer struct {
	mu    sync.Mutex // RarFS shares volume state between opens
	path  string
	rfs   *rardecode.RarFS
	seq   *rardecode.ReadCloser // solid archives: kept after the last entry read
	pages []string
	lim   Limits
}

func openRar(p string, lim Limits) (Container, error) {
	if err := checkRarLimits(p, lim); err != nil {
		return nil, err
	}
	rfs, err := rardecode.OpenFS(p, rardecode.MaxDictionarySize(maxRarDict))
	if err != nil {
		return nil, err
	}
	c := &rarContainer{path: p, rfs: rfs, lim: lim}
	n := 0
	err = fs.WalkDir(rfs, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if n++; lim.MaxEntries > 0 && n > lim.MaxEntries {
			return ErrTooMany
		}
		if !d.IsDir() && isPage(name) {
			c.pages = append(c.pages, name)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(c.pages, func(i, j int) bool { return PageLess(c.pages[i], c.pages[j]) })
	return c, nil
}

func (c *rarContainer) Pages() int { return len(c.pages) }

func (c *rarContainer) Name(i int) string { return c.pages[i] }

// Page reads one page, then closes the solid decoders beyond the cap.
func (c *rarContainer) Page(i int) (io.ReadCloser, string, error) {
	rc, typ, err := c.read(i)
	trimSeqs() // after c.mu is released, so no container waits on another
	return rc, typ, err
}

// read reads the whole entry under the lock (pages are a few MiB, capped by
// MaxEntryBytes) so concurrent requests never interleave on the shared decoder.
func (c *rarContainer) read(i int) (io.ReadCloser, string, error) {
	if i < 0 || i >= len(c.pages) {
		return nil, "", ErrNoPage
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	f, err := c.rfs.Open(c.pages[i])
	if errors.Is(err, rardecode.ErrSolidOpen) {
		b, err := c.solidEntry(c.pages[i])
		if err != nil {
			return nil, "", err
		}
		return io.NopCloser(bytes.NewReader(b)), ImageType(c.pages[i]), nil
	}
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, "", err
	}
	if c.lim.MaxEntryBytes > 0 && st.Size() > c.lim.MaxEntryBytes {
		return nil, "", ErrTooLarge
	}
	var r io.Reader = f
	if c.lim.MaxEntryBytes > 0 {
		r = io.LimitReader(f, c.lim.MaxEntryBytes+1)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, "", err
	}
	if c.lim.MaxEntryBytes > 0 && int64(len(b)) > c.lim.MaxEntryBytes {
		return nil, "", ErrTooLarge
	}
	return io.NopCloser(bytes.NewReader(b)), ImageType(c.pages[i]), nil
}

// solidEntry reads one entry of a solid archive. Its data depends on every
// entry before it, so it comes from a sequential reader kept open after the
// last entry read: turning pages forwards decodes each entry once, and a page
// behind the reader starts it over. Next decodes and discards the entries in
// between (rardecode keeps the dictionary).
func (c *rarContainer) solidEntry(name string) ([]byte, error) {
	for attempt := 0; attempt < 2; attempt++ {
		if c.seq == nil {
			rc, err := rardecode.OpenReader(c.path, rardecode.MaxDictionarySize(maxRarDict))
			if err != nil {
				return nil, err
			}
			c.seq = rc
		}
		for {
			h, err := c.seq.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				c.closeSeq()
				return nil, err
			}
			limit := c.lim.MaxEntryBytes
			if limit <= 0 {
				limit = math.MaxInt64 - 1
			}
			if h.UnPackedSize > limit {
				c.closeSeq()
				return nil, ErrTooLarge
			}
			if strings.TrimPrefix(path.Clean(h.Name), "/") != name {
				// Bound decompression of skipped solid entries too: Next() would
				// otherwise decompress an arbitrarily large preceding entry.
				if !h.IsDir {
					n, err := io.Copy(io.Discard, io.LimitReader(c.seq, limit+1))
					if err != nil {
						c.closeSeq()
						return nil, err
					}
					if n > limit {
						c.closeSeq()
						return nil, ErrTooLarge
					}
				}
				continue
			}
			b, err := io.ReadAll(io.LimitReader(c.seq, limit+1))
			if err != nil {
				c.closeSeq()
				return nil, err
			}
			if int64(len(b)) > limit {
				c.closeSeq()
				return nil, ErrTooLarge
			}
			keepSeq(c)
			return b, nil
		}
		c.closeSeq() // the page is behind the reader: start over once
	}
	return nil, ErrNoPage
}

func (c *rarContainer) closeSeq() error {
	if c.seq == nil {
		return nil
	}
	forgetSeq(c)
	err := c.seq.Close()
	c.seq = nil
	return err
}

func (c *rarContainer) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closeSeq()
}
