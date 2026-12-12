package panel

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"davish/internal/media"
)

func (p *panel) serve(ctx context.Context, assets fs.FS, ready func(string) error) error {
	page, err := fs.ReadFile(assets, "panel.html")
	if err != nil {
		return errors.New("panel assets are missing from the build")
	}
	var nonce [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return errors.New("could not create a panel URL")
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp4", "127.0.0.1:0")
	if err != nil {
		return errors.New("could not open a panel listener")
	}
	defer listener.Close() //nolint:errcheck // Serve also closes the listener.

	host := listener.Addr().String()
	root := "/" + hex.EncodeToString(nonce[:]) + "/"
	server := &http.Server{
		Handler:           p.handler(host, root, page, assets),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       30 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	stop := context.AfterFunc(ctx, func() { _ = server.Close() })
	defer stop()
	if ctx.Err() != nil {
		return errors.New("panel bridge closed before launch")
	}
	if err := ready("http://" + host + root); err != nil {
		return err
	}
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return errors.New("panel listener stopped")
	}
	return nil
}

func (p *panel) handler(host, root string, page []byte, assets fs.FS) http.Handler {
	self := "http://" + host
	var opened atomic.Bool
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Stream bindings replace this with a per-write deadline after
		// flushing their first frame.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(40 * time.Second))
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy",
			"default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self' data:; "+
				"media-src 'self'; connect-src 'self'; frame-ancestors "+p.origin+"; base-uri 'none'; form-action 'none'")
		origin := r.Header.Get("Origin")
		if r.Host != host || len(r.Header.Values("Origin")) > 1 ||
			(origin != "" && origin != self && origin != p.origin) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.URL.RawQuery != "" || r.URL.RawPath != "" {
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodGet && r.ContentLength == 0 && r.URL.Path == root {
			if !opened.CompareAndSwap(false, true) {
				http.Error(w, "panel URL already used", http.StatusGone)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(page)
			return
		}
		path, underRoot := strings.CutPrefix(r.URL.Path, root)
		if !underRoot || !opened.Load() || (origin != "" && origin != self) || !fromPanel(r, self, root) {
			http.NotFound(w, r)
			return
		}
		if name, bindingPath := strings.CutPrefix(path, "api/bindings/"); bindingPath {
			contentType := r.Header.Get("Content-Type")
			allowed := contentType == "application/json"
			if name == "FilesUpload" && p.streams[name] != nil {
				mediaType, _, err := mime.ParseMediaType(contentType)
				allowed = err == nil && mediaType == "multipart/form-data"
			}
			if r.Method != http.MethodPost || origin != self || !allowed {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			p.callBinding(w, r, name)
			return
		}
		if p.media != nil && strings.HasPrefix("/"+path, media.Prefix) {
			mediaRequest := r.Clone(r.Context())
			mediaRequest.URL.Path = "/" + path
			p.media.ServeHTTP(w, mediaRequest)
			return
		}
		if r.Method != http.MethodGet || r.ContentLength != 0 {
			http.NotFound(w, r)
			return
		}
		switch {
		case path == "api/panel":
			writeJSON(w, http.StatusOK, struct {
				Host         string `json:"host"`
				Module       string `json:"module"`
				ParentOrigin string `json:"parentOrigin"`
				Theme        string `json:"theme,omitempty"`
				Unavailable  string `json:"unavailable,omitempty"`
			}{p.host, p.module, p.origin, p.theme, p.unavailable})
		case strings.HasPrefix(path, "assets/") && fs.ValidPath(path) && !strings.HasSuffix(path, "/"):
			http.ServeFileFS(w, r, assets, path) //nolint:gosec // Embedded assets only. ValidPath rejects traversal.
		default:
			http.NotFound(w, r)
		}
	})
}

// fromPanel reports whether a subresource was asked for by the panel's own
// document. The frame's parent is always another origin, so the frame is a
// third-party frame, and WebKit trims a third-party frame's referrer to the
// origin before its requests leave it. Requiring the nonce path in the referrer
// therefore refused the page its own module API and fonts in every packaged
// window. The referrer adds no boundary the rest does not already hold: the
// one-use nonce in the URL, the Host check and the Origin check are what an
// attacker who has the URL cannot forge, and a client that has the URL can send
// any referrer it likes. It is allowed to name the document (the nonce path) or
// the bare origin, as internal/ports already allows for the same shape.
func fromPanel(r *http.Request, self, root string) bool {
	if r.Header.Get("Origin") == self {
		return true
	}
	referer := r.Header.Get("Referer")
	return referer == self || referer == self+"/" || strings.HasPrefix(referer, self+root)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
