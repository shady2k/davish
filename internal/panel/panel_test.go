package panel

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"davish/internal/runner"
	"davish/internal/shellx"
)

type runFunc func(context.Context, string, string, shellx.Command) (runner.Result, error)

func (f runFunc) Run(ctx context.Context, host, app string, cmd shellx.Command) (runner.Result, error) {
	return f(ctx, host, app, cmd)
}

func TestPanelUsesOnlyTheSelectedHostAndModule(t *testing.T) {
	source := runFunc(func(_ context.Context, host, app string, cmd shellx.Command) (runner.Result, error) {
		if host != "one-host" || app != services || !strings.HasPrefix(cmd.String(), "systemctl list-units ") {
			return runner.Result{}, errors.New("unexpected service request")
		}
		return runner.Result{Stdout: []byte(`[{"unit":"demo.service","active":"active","description":"<script>not markup</script>"}]`)}, nil
	})
	if _, err := New("one-host", "terminal", source); err == nil {
		t.Fatal("terminal module accepted")
	}
	if _, err := New("", services, source); err == nil {
		t.Fatal("missing host accepted")
	}
	if _, err := New("one-host", services, nil); err == nil {
		t.Fatal("missing runner accepted")
	}
	p, err := New("one-host", services, source)
	if err != nil {
		t.Fatal(err)
	}
	const (
		host = "127.0.0.1:49152"
		root = "/bootstrap/"
		self = "http://" + host
	)
	handler := p.handler(host, root, map[string]messages{
		"en": {Title: "Services"},
		"fr": {Title: "Services FR", States: map[string]string{"active": "En cours"}},
	})
	for _, tt := range []struct {
		name, method, path, origin, requestHost string
		want                                    int
	}{
		{"stylesheet before bootstrap", "GET", root + "panel.css", self, host, 404},
		{"incorrect host", "GET", root, "", "127.0.0.1:49153", 403},
		{"foreign bootstrap origin", "GET", root, "https://example.invalid", host, 403},
		{"cannot supply another host", "GET", root + "?host=two", self, host, 404},
		{"bootstrap", "GET", root, "", host, 200},
		{"reload", "GET", root, "", host, 410},
		{"no terminal", "GET", root + "terminal", self, host, 404},
		{"no server list", "GET", root + "servers", self, host, 404},
		{"no authentication", "GET", root + "login", self, host, 404},
		{"no desktop entry", "GET", "/index.html", self, host, 404},
		{"stylesheet without origin", "GET", root + "panel.css", "", host, 404},
		{"stylesheet with same-origin referrer", "GET", root + "panel.css", "", host, 200},
		{"no write operation", "POST", root, self, host, 404},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(tt.method, "http://"+tt.requestHost+tt.path, nil)
			r.Header.Set("Origin", tt.origin)
			r.Header.Set("Accept-Language", "fr-CA,en;q=0.5")
			if tt.name == "stylesheet with same-origin referrer" {
				r.Header.Set("Referer", self+root)
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != tt.want {
				t.Fatalf("status %d, want %d", w.Code, tt.want)
			}
			if w.Header().Get("Cache-Control") != "no-store" ||
				!strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors "+frameOrigin) ||
				w.Header().Get("Access-Control-Allow-Origin") != "" || w.Header().Get("Set-Cookie") != "" {
				t.Fatal("unexpected panel response headers")
			}
			if tt.name == "bootstrap" {
				for _, want := range []string{"one-host", "demo.service", "En cours", "&lt;script&gt;not markup&lt;/script&gt;"} {
					if !strings.Contains(w.Body.String(), want) {
						t.Errorf("panel page is missing %q", want)
					}
				}
			}
		})
	}
}
