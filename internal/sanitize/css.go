package sanitize

import (
	"bytes"
	"html"
	"regexp"
	"strings"
)

var (
	cssURL    = regexp.MustCompile(`(?i)url\(\s*(?:"((?:\\.|[^"\\])*)"|'((?:\\.|[^'\\])*)'|([^)]*?))\s*\)`)
	cssImport = regexp.MustCompile(`(?i)@import\b(?:"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[^;{}'"])*(?:;|$)`)
)

// stripCSSComments removes /* ... */ comments outside quoted strings, replacing
// each with a space so adjacent tokens cannot merge into a new keyword.
func stripCSSComments(src []byte) []byte {
	if !bytes.Contains(src, []byte("/*")) {
		return src
	}
	out := make([]byte, 0, len(src))
	var quote byte
	for i := 0; i < len(src); i++ {
		c := src[i]
		if quote != 0 {
			out = append(out, c)
			if c == '\\' && i+1 < len(src) {
				i++
				out = append(out, src[i])
			} else if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			out = append(out, c)
			continue
		}
		if c == '/' && i+1 < len(src) && src[i+1] == '*' {
			end := bytes.Index(src[i+2:], []byte("*/"))
			out = append(out, ' ')
			if end < 0 {
				break
			}
			i += 2 + end + 1
			continue
		}
		out = append(out, c)
	}
	return out
}

// CSS rewrites url() references to served same-book URLs and drops @import
// rules. Anything unresolvable becomes url("") so the browser loads nothing;
// the CSP on /read/* is the second fence.
func CSS(src []byte, resolve func(ref string) (string, bool)) []byte {
	src = stripCSSComments(src)
	src = cssImport.ReplaceAll(src, nil)
	return cssURL.ReplaceAllFunc(src, func(m []byte) []byte {
		g := cssURL.FindSubmatch(m)
		ref := strings.TrimSpace(string(bytes.Join([][]byte{g[1], g[2], g[3]}, nil)))
		if u, ok := resolve(ref); ok {
			return []byte(`url("` + u + `")`)
		}
		return []byte(`url("")`)
	})
}

// Document wraps a sanitized chapter into a complete HTML page: the reader's base
// stylesheet first, then the book's stylesheets and its own <style> blocks.
func Document(p Page, base string) []byte {
	var b bytes.Buffer
	b.WriteString(`<!doctype html><html` + p.Root + `><head><meta charset="utf-8">`)
	b.WriteString(`<meta name="viewport" content="width=device-width, initial-scale=1">`)
	b.WriteString(`<link rel="stylesheet" href="` + html.EscapeString(base) + `">`)
	for _, s := range p.Sheets {
		b.WriteString(`<link rel="stylesheet" href="` + html.EscapeString(s) + `">`)
	}
	for _, s := range p.Styles {
		b.WriteString(`<style>`)
		b.Write(s)
		b.WriteString(`</style>`)
	}
	b.WriteString(`</head><body` + p.BodyAttrs + `>`)
	b.Write(p.Body)
	b.WriteString(`</body></html>`)
	return b.Bytes()
}
