package panel

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"io/fs"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"golang.org/x/text/language"

	"davish/internal/apperr"
)

const frameOrigin = "wails://localhost"

//go:embed services.html
var servicesHTML string

//go:embed panel.css
var panelCSS []byte

var page = template.Must(template.New(services).Parse(servicesHTML))

type messages struct {
	Title       string
	Empty       string
	States      map[string]string
	Unavailable string
	ToolMissing string
	Failed      string
}

type pageData struct {
	Host, Language, Direction, Error string
	Text                             messages
	Rows                             []serviceRow
}

type serviceRow struct {
	Name, Description, State string
}

// Serve makes the panel available until ctx ends. ready receives its one-use
// bootstrap URL, after the loopback listener is bound.
func (p *Panel) Serve(ctx context.Context, assets fs.FS, ready func(string) error) error {
	catalog, err := fs.ReadFile(assets, "panel-messages.json")
	if err != nil {
		return errors.New("panel messages are missing from the build")
	}
	var labels map[string]messages
	if err := json.Unmarshal(catalog, &labels); err != nil || labels["en"].Title == "" {
		return errors.New("invalid panel messages")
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
		Handler:           p.handler(host, root, labels),
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      40 * time.Second,
		IdleTimeout:       30 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	stop := context.AfterFunc(ctx, func() { _ = server.Close() })
	defer stop()
	if ctx.Err() != nil {
		return nil
	}
	if err := ready("http://" + host + root); err != nil {
		return err
	}
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return errors.New("panel listener stopped")
	}
	return nil
}

func (p *Panel) handler(host, root string, labels map[string]messages) http.Handler {
	self := "http://" + host
	var opened atomic.Bool
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy",
			"default-src 'none'; style-src 'self'; frame-ancestors "+frameOrigin+"; base-uri 'none'; form-action 'none'")
		origin := r.Header.Get("Origin")
		if r.Host != host || len(r.Header.Values("Origin")) > 1 ||
			(origin != "" && origin != self && origin != frameOrigin) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet || r.URL.RawQuery != "" || r.ContentLength != 0 {
			http.NotFound(w, r)
			return
		}
		switch r.URL.Path {
		case root:
			if !opened.CompareAndSwap(false, true) {
				http.Error(w, "panel URL already used", http.StatusGone)
				return
			}
			p.serveServices(w, r, labels)
		case root + "panel.css":
			if !opened.Load() || (origin != self && r.Referer() != self+root) {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
			_, _ = w.Write(panelCSS)
		default:
			http.NotFound(w, r)
		}
	})
}

func selectLanguage(header string, labels map[string]messages) string {
	tags, _, _ := language.ParseAcceptLanguage(header)
	for _, tag := range tags {
		base, _ := tag.Base()
		if code := base.String(); labels[code].Title != "" {
			return code
		}
	}
	return "en"
}

func (p *Panel) serveServices(w http.ResponseWriter, r *http.Request, labels map[string]messages) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	lang := selectLanguage(r.Header.Get("Accept-Language"), labels)
	text := labels[lang]
	data := pageData{Host: p.host, Language: lang, Direction: "ltr", Text: text}
	if lang == "ar" {
		data.Direction = "rtl"
	}
	units, err := p.list(ctx)
	if err != nil {
		var failure *apperr.Error
		switch {
		case errors.As(err, &failure) && failure.Code == apperr.CmdMissing:
			data.Error = text.ToolMissing
		case failure != nil && failure.Code == apperr.ConnNotConnected:
			data.Error = text.Unavailable
		default:
			data.Error = text.Failed
		}
	}
	for _, unit := range units {
		state := text.States[unit.Active]
		if state == "" {
			state = unit.Active
		}
		data.Rows = append(data.Rows, serviceRow{unit.Name, unit.Description, state})
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = page.Execute(w, data)
}
