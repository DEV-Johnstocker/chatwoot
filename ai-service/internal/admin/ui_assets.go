// The packed part of Web Awesome (menus, dialogs) that the signed-in pages use:
// a script, its styles and an icon file, made in web/ and committed here, so
// the service is built without Node. The sign-in pages load none of it, and
// every other page still works when it does not load. Our own movement rules
// (pronto-motion.js, not packed from web/) are served the same way, to all pages.
//
// Each file's address holds a hash of its content, so a browser may keep it
// for good and a new release is a new address. They hold nothing private.
// Issue: DEV-Johnstocker/chatwoot#1
package admin

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
)

//go:embed static/pronto-motion.js static/pronto-ui.js static/pronto-ui.css static/pronto-icons.svg
var uiFS embed.FS

// uiAsset is one packed file, as it is and compressed.
type uiAsset struct {
	path, kind   string
	plain, small []byte
}

// uiAssets are the packed files by the name the templates use.
var uiAssets = map[string]uiAsset{
	"script": newUIAsset("pronto-ui", ".js", "text/javascript; charset=utf-8"),
	"styles": newUIAsset("pronto-ui", ".css", "text/css; charset=utf-8"),
	"motion": newUIAsset("pronto-motion", ".js", "text/javascript; charset=utf-8"),
	"icons":  newUIAsset("pronto-icons", ".svg", "image/svg+xml"),
}

// newUIAsset reads a file built into the program: failing is a broken build, so
// it stops the start, as a broken template does.
func newUIAsset(stem, ext, kind string) uiAsset {
	plain, err := uiFS.ReadFile("static/" + stem + ext)
	if err != nil {
		panic(err)
	}
	var small bytes.Buffer
	z, err := gzip.NewWriterLevel(&small, gzip.BestCompression)
	if err == nil {
		_, err = z.Write(plain)
	}
	if err == nil {
		err = z.Close()
	}
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(plain)
	return uiAsset{path: "/admin/static/" + stem + "." + hex.EncodeToString(sum[:6]) + ext, kind: kind, plain: plain, small: small.Bytes()}
}

// uiPath is the address of a packed file, for the templates.
func uiPath(name string) string { return uiAssets[name].path }

// ServeHTTP sends the file. Whatever wraps it has set no-store; only this
// answer may be kept, never a refusal. It is private because /admin can be
// behind a password.
func (a uiAsset) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", a.kind)
	h.Set("Cache-Control", "private, max-age=31536000, immutable")
	h.Set("Vary", "Accept-Encoding")
	body := a.plain
	if takesGzip(r.Header.Get("Accept-Encoding")) {
		h.Set("Content-Encoding", "gzip")
		body = a.small
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	_, _ = w.Write(body)
}

// takesGzip reports whether an Accept-Encoding header names gzip and does not
// refuse it with a weight of zero (RFC 9110 §12.5.3).
func takesGzip(header string) bool {
	for _, part := range strings.Split(header, ",") {
		name, params, _ := strings.Cut(part, ";")
		if !strings.EqualFold(strings.TrimSpace(name), "gzip") {
			continue
		}
		weight, weighed := strings.CutPrefix(strings.ToLower(strings.TrimSpace(params)), "q=")
		q, err := strconv.ParseFloat(strings.TrimSpace(weight), 64)
		return !weighed || err == nil && q > 0
	}
	return false
}
