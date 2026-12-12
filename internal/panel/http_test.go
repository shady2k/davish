package panel

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestPanelOneUsePageAndSameOriginBindings(t *testing.T) {
	const host = "127.0.0.1:4321"
	page := Page{ParentOrigin: "wails://localhost", Theme: "light"}
	api := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	handler := page.handler(host, "/token/", nil, fstest.MapFS{}, api)
	call := func(method, authority, target, origin string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "http://"+authority+target, nil)
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}
	tests := []struct {
		method, authority, path, origin string
		status                          int
	}{
		{http.MethodPost, host, "/token/api/bindings/FilesHome", "http://" + host, http.StatusNotFound},
		{http.MethodGet, "attacker.invalid", "/token/", "", http.StatusForbidden},
		{http.MethodGet, host, "/token/", "", http.StatusOK},
		{http.MethodGet, host, "/token/", "", http.StatusGone},
		{http.MethodPost, host, "/token/api/bindings/FilesHome", "", http.StatusForbidden},
		{http.MethodPost, host, "/token/api/bindings/FilesHome", "wails://localhost", http.StatusForbidden},
		{http.MethodPost, host, "/token/api/bindings/FilesHome", "http://" + host, http.StatusNoContent},
	}
	for _, test := range tests {
		got := call(test.method, test.authority, test.path, test.origin)
		if got.Code != test.status {
			t.Fatalf("%s %s with origin %q: got %d, want %d", test.method, test.path, test.origin, got.Code, test.status)
		}
		if csp := got.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors wails://localhost") ||
			!strings.Contains(csp, "sandbox allow-scripts allow-same-origin") {
			t.Fatalf("panel response escaped the sandbox policy: %q", csp)
		}
	}
}
