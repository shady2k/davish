package panel

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Page is the launcher-validated context exposed to the embedded applet.
type Page struct {
	Host         string `json:"host"`
	Module       string `json:"module"`
	ParentOrigin string `json:"parentOrigin"`
	Theme        string `json:"theme"`
	HostKind     string `json:"hostKind"`
	ServerID     string `json:"serverID"`
}

// ValidOrigin admits one concrete origin usable as a CSP source expression.
func ValidOrigin(origin string) bool {
	match := originPattern.FindStringSubmatch(origin)
	if match == nil {
		return false
	}
	if match[1] == "" {
		return true
	}
	_, err := strconv.ParseUint(match[1], 10, 16)
	return err == nil
}

var originPattern = regexp.MustCompile(`^[a-z][a-z0-9+.-]*://[a-z0-9-]+(?:\.[a-z0-9-]+)*(?::([1-9][0-9]{0,4}))?$`)

// Serve announces a one-use URL after opening the panel's only listener.
func Serve(ctx context.Context, page Page, assets fs.FS, api http.Handler, ready func(string) error) error {
	if !ValidOrigin(page.ParentOrigin) || (page.Theme != "light" && page.Theme != "dark") {
		return errors.New("invalid panel origin or theme")
	}
	body, err := fs.ReadFile(assets, "panel.html")
	if err != nil {
		return err
	}
	body = []byte(strings.Replace(string(body), `<html lang="en">`, `<html lang="en" data-theme="`+page.Theme+`">`, 1))
	var nonce [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer func() { _ = listener.Close() }()
	host := listener.Addr().String()
	root := "/" + hex.EncodeToString(nonce[:]) + "/"
	server := &http.Server{
		Handler:           page.handler(host, root, body, assets, api),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       30 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	stop := context.AfterFunc(ctx, func() { _ = server.Close() })
	defer stop()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := ready("http://" + host + root); err != nil {
		return err
	}
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func (p Page) handler(host, root string, body []byte, assets fs.FS, api http.Handler) http.Handler {
	self := "http://" + host
	var opened atomic.Bool
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy",
			"default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; font-src 'self'; "+
				"img-src 'self' data: blob:; media-src 'self' blob:; connect-src 'self'; object-src 'none'; "+
				"base-uri 'none'; form-action 'none'; sandbox allow-scripts allow-same-origin allow-forms; frame-ancestors "+p.ParentOrigin)
		origin := r.Header.Get("Origin")
		if r.Host != host || len(r.Header.Values("Origin")) > 1 || (origin != "" && origin != self) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.URL.RawQuery != "" || r.URL.RawPath != "" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == root && r.Method == http.MethodGet && r.ContentLength == 0 {
			if !opened.CompareAndSwap(false, true) {
				http.Error(w, "panel URL already used", http.StatusGone)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(body)
			return
		}
		path, ok := strings.CutPrefix(r.URL.Path, root)
		if !ok || !opened.Load() {
			http.NotFound(w, r)
			return
		}
		if strings.HasPrefix(path, "api/bindings/") {
			if r.Method != http.MethodPost || origin != self {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			http.StripPrefix(strings.TrimSuffix(root, "/"), api).ServeHTTP(w, r)
			return
		}
		referer := r.Referer()
		isMedia := strings.HasPrefix(path, "media/")
		readMethod := r.Method == http.MethodGet || (isMedia && r.Method == http.MethodHead)
		if !readMethod || r.ContentLength != 0 ||
			(origin != self && referer != self && referer != self+"/" && !strings.HasPrefix(referer, self+root)) {
			http.NotFound(w, r)
			return
		}
		switch {
		case isMedia:
			http.StripPrefix(strings.TrimSuffix(root, "/"), api).ServeHTTP(w, r)
		case path == "api/panel":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(p)
		case strings.HasPrefix(path, "assets/") && fs.ValidPath(path) && !strings.HasSuffix(path, "/"):
			http.ServeFileFS(w, r, assets, path) //nolint:gosec // A validated name inside embedded assets.
		default:
			http.NotFound(w, r)
		}
	})
}
