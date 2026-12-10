package panel

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"davish/internal/apperr"
	"davish/internal/conn"
	"davish/internal/svc"
)

const testOrigin = "https://launcher.example"

func servePeer(t *testing.T, version any) (*bridge, net.Conn) {
	t.Helper()
	socket, token, peers := listen(t, version)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	b, err := openBridge(ctx, cancel, socket, token)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.cancel)
	return b, <-peers
}

func listen(t *testing.T, version any) (string, string, <-chan net.Conn) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("requires Unix socket permissions")
	}
	dir, err := os.MkdirTemp("", "davish-panel-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "panel.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		t.Fatal(err)
	}
	token := hex.EncodeToString(secret[:])
	peers := make(chan net.Conn, 1)
	done := make(chan struct{})
	t.Cleanup(func() {
		_ = listener.Close()
		<-done
		select {
		case wire := <-peers:
			_ = wire.Close()
		default:
		}
	})
	go func() {
		defer close(done)
		wire, err := listener.Accept()
		if err != nil {
			return
		}
		_ = wire.SetDeadline(time.Now().Add(5 * time.Second))
		var hello struct{ Op, Version, Token string }
		if err := json.NewDecoder(wire).Decode(&hello); err != nil ||
			hello.Op != "hello" || hello.Version != "davish-panel-v4" || hello.Token != token {
			t.Error("invalid child handshake")
			_ = wire.Close()
			return
		}
		if err := json.NewEncoder(wire).Encode(map[string]any{"op": "hello", "version": version, "hostKind": "local"}); err != nil {
			t.Error(err)
			_ = wire.Close()
			return
		}
		peers <- wire
	}()
	return path, token, peers
}

func TestRefusesVersionBeforeBootstrap(t *testing.T) {
	socket, token, _ := listen(t, "davish-panel-v3")
	ready := false
	err := Serve(t.Context(), "Local", "services", testOrigin, "", socket, token,
		fstest.MapFS{"panel.html": {Data: []byte("<html>")}}, func(string) error { ready = true; return nil })
	if err == nil || !strings.Contains(err.Error(), "davish-panel-v4") || ready {
		t.Fatalf("handshake error = %v, URL announced = %t", err, ready)
	}
}

func TestTypedListOnTheWire(t *testing.T) {
	b, peer := servePeer(t, bridgeVersion)
	defer peer.Close() //nolint:errcheck // test socket
	if _, err := b.Exec(t.Context(), conn.ExecRequest{Action: conn.SystemdListUnits{Format: "unknown"}}); !errors.Is(err, conn.ErrUnsupported) {
		t.Fatalf("foreign operation error = %v", err)
	}
	result := execList(t, b, peer)
	reply := `{"op":"exec","id":1,"exit":0,"stdout":"W10=","stderr":""}` + "\n"
	if _, err := io.WriteString(peer, reply); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

func TestInterruptedList(t *testing.T) {
	for _, name := range []string{"disconnected", "cancelled", "policy_denied", "output_truncated", "invalid", "wrong-id"} {
		t.Run(name, func(t *testing.T) {
			b, peer := servePeer(t, bridgeVersion)
			defer peer.Close() //nolint:errcheck // test socket
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			result := execListContext(ctx, t, b, peer)
			switch name {
			case "disconnected":
				_ = peer.Close()
			case "cancelled":
				cancel()
				b.cancel()
				var buf [1]byte
				if _, err := peer.Read(buf[:]); !errors.Is(err, io.EOF) {
					t.Fatalf("launcher did not observe cancellation: %v", err)
				}
			case "policy_denied", "output_truncated":
				_, _ = io.WriteString(peer, `{"op":"exec","id":1,"error":"`+name+`"}`+"\n")
			case "invalid":
				_, _ = io.WriteString(peer, `{"op":"exec","id":1,"exit":0,"stdout":"cGFydGlhbA==","stderr":"","exit":0}`+"\n")
			case "wrong-id":
				_, _ = io.WriteString(peer, `{"op":"exec","id":2,"exit":0,"stdout":"","stderr":""}`+"\n")
			}
			err := <-result
			var app *apperr.Error
			switch name {
			case "disconnected":
				if !errors.As(err, &app) || app.Code != apperr.ConnNotConnected {
					t.Fatalf("connection error = %v", err)
				}
			case "cancelled":
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancellation error = %v", err)
				}
			case "policy_denied":
				if !errors.As(err, &app) || app.Code != apperr.FSPermissionDenied {
					t.Fatalf("denied error = %v", err)
				}
			case "output_truncated":
				if !errors.Is(err, conn.ErrTruncated) {
					t.Fatalf("truncation error = %v", err)
				}
			case "invalid", "wrong-id":
				if !errors.As(err, &app) || app.Code != apperr.Internal {
					t.Fatalf("invalid frame error = %v", err)
				}
			}
		})
	}
}

func execList(t *testing.T, b *bridge, peer net.Conn) <-chan error {
	t.Helper()
	return execListContext(t.Context(), t, b, peer)
}

func execListContext(ctx context.Context, t *testing.T, b *bridge, peer net.Conn) <-chan error {
	t.Helper()
	result := make(chan error, 1)
	go func() {
		_, err := b.Exec(ctx, conn.ExecRequest{Action: conn.SystemdListUnits{Format: string(svc.UnitsJSON)}})
		result <- err
	}()
	line, err := bufio.NewReader(peer).ReadString('\n')
	if err != nil || line != `{"op":"exec","id":1,"action":"systemd.list-units","args":{"format":"json"}}`+"\n" {
		t.Fatalf("list request %q, %v", line, err)
	}
	return result
}

func TestSingleBootstrapAndOrigin(t *testing.T) {
	p := &panel{host: "one host", module: services, origin: testOrigin}
	const self = "http://127.0.0.1:7788"
	h := p.handler("127.0.0.1:7788", "/one/", []byte("<html>panel"), fstest.MapFS{})
	for _, tt := range []struct {
		url, origin, referer string
		status               int
	}{
		{self + "/one/api/panel", self, "", http.StatusNotFound},
		{"http://example.test/one/", testOrigin, "", http.StatusForbidden},
		{self + "/one/", "https://example.test", "", http.StatusForbidden},
		{self + "/one/", testOrigin, "", http.StatusOK},
		{self + "/one/api/panel", testOrigin, "", http.StatusNotFound},
		{self + "/one/api/panel", "", self + "/one/", http.StatusOK},
		{self + "/one/", testOrigin, "", http.StatusGone},
	} {
		req := httptest.NewRequest(http.MethodGet, tt.url, nil)
		if tt.origin != "" {
			req.Header.Set("Origin", tt.origin)
		}
		if tt.referer != "" {
			req.Header.Set("Referer", tt.referer)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tt.status {
			t.Errorf("%s from %q: status = %d, want %d", tt.url, tt.origin, rec.Code, tt.status)
		}
		if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "frame-ancestors "+testOrigin+";") {
			t.Fatal("missing embedding policy")
		}
	}
}

// The frame's parent is always another origin, so the frame is a third-party
// frame and WebKit trims its referrer to the bare origin before its requests
// leave it. The document, the module API and the assets must still be served;
// only a request that names another origin is refused.
func TestThirdPartyFrameLoadsTheModule(t *testing.T) {
	const self = "http://127.0.0.1:7788"
	p := &panel{host: "one host", module: services, origin: testOrigin, theme: "dark"}
	h := p.handler("127.0.0.1:7788", "/one/", []byte("<html>panel"),
		fstest.MapFS{"assets/font.woff2": {Data: []byte("font")}})
	get := func(t *testing.T, url, origin, referer string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, url, nil)
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if referer != "" {
			req.Header.Set("Referer", referer)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	if rec := get(t, self+"/one/", "", ""); rec.Code != http.StatusOK {
		t.Fatalf("the framed document: status = %d, want %d", rec.Code, http.StatusOK)
	}
	// What the frame sends once it is inside a parent of another origin: the
	// referrer stops at the origin and no Origin header accompanies a fetch of
	// its own origin.
	api := get(t, self+"/one/api/panel", "", self+"/")
	if api.Code != http.StatusOK {
		t.Fatalf("the module API from an origin-only referrer: status = %d, want %d", api.Code, http.StatusOK)
	}
	var boot struct {
		Host, Module, ParentOrigin, Theme string
	}
	if err := json.Unmarshal(api.Body.Bytes(), &boot); err != nil {
		t.Fatal(err)
	}
	if boot.Host != p.host || boot.Module != p.module || boot.ParentOrigin != testOrigin || boot.Theme != "dark" {
		t.Fatalf("the module API answered %+v", boot)
	}
	if rec := get(t, self+"/one/assets/font.woff2", "", self+"/"); rec.Code != http.StatusOK {
		t.Fatalf("an asset from an origin-only referrer: status = %d, want %d", rec.Code, http.StatusOK)
	}
	if rec := get(t, self+"/one/api/panel", testOrigin, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("a request from the embedding origin itself: status = %d, want %d", rec.Code, http.StatusNotFound)
	}
	if rec := get(t, self+"/one/api/panel", "https://example.test", self+"/"); rec.Code != http.StatusForbidden {
		t.Fatalf("a request from another origin: status = %d, want %d", rec.Code, http.StatusForbidden)
	}
	if rec := get(t, "http://example.test/one/api/panel", "", self+"/"); rec.Code != http.StatusForbidden {
		t.Fatalf("a request addressed to another host: status = %d, want %d", rec.Code, http.StatusForbidden)
	}
	if rec := get(t, self+"/one/api/panel", "", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("a request that names no document: status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestOnlyOwnOriginCanActOnAService(t *testing.T) {
	b, peer := servePeer(t, bridgeVersion)
	t.Cleanup(func() { _ = peer.Close() })
	const host = "127.0.0.1:7788"
	const self = "http://" + host
	p := &panel{
		host: "Linux", module: services, origin: testOrigin,
		bindings: serviceBindings(svc.NewWithTransport(b.transportSource()), panelHostID),
	}
	handler := p.handler(host, "/one/", []byte("<html>panel"), fstest.MapFS{})
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, self+"/one/", nil))

	call := func(origin, name, body string) int {
		req := httptest.NewRequest(http.MethodPost, self+"/one/api/bindings/"+name, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code
	}
	if got := call(testOrigin, "ServicesAct", `["test.service","restart"]`); got != http.StatusNotFound {
		t.Fatalf("parent action returned HTTP %d", got)
	}
	if got := call(self, "Exec", `["test.service","restart"]`); got != http.StatusNotFound {
		t.Fatalf("unknown binding returned HTTP %d", got)
	}
	if got := call(self, "ServicesAct", `["foreign","test.service","restart"]`); got != http.StatusBadRequest {
		t.Fatalf("browser-supplied host returned HTTP %d", got)
	}
	if got := call(self, "ServicesAct", `["test.service","enable"]`); got != http.StatusBadGateway {
		t.Fatalf("foreign action returned HTTP %d", got)
	}

	result := make(chan int, 1)
	go func() { result <- call(self, "ServicesAct", `["test.service","restart"]`) }()
	line, err := bufio.NewReader(peer).ReadString('\n')
	if err != nil || line != `{"op":"exec","id":1,"action":"systemd.act","args":{"unit":"test.service","action":"restart"}}`+"\n" {
		t.Fatalf("action frame %q, error %v", line, err)
	}
	if _, err := io.WriteString(peer, `{"op":"exec","id":1,"exit":0,"stdout":"","stderr":""}`+"\n"); err != nil {
		t.Fatal(err)
	}
	if got := <-result; got != http.StatusOK {
		t.Fatalf("typed action returned HTTP %d", got)
	}
}
