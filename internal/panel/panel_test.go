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
	"davish/internal/audit"
	"davish/internal/conn"
	"davish/internal/shellx"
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
			hello.Op != "hello" || hello.Version != bridgeVersion || hello.Token != token {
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

func TestV6RefusesV5BeforeBootstrap(t *testing.T) {
	socket, token, _ := listen(t, "davish-panel-v5")
	ready := false
	err := Serve(t.Context(), "Local", "services", testOrigin, "", socket, token,
		fstest.MapFS{"panel.html": {Data: []byte("<html>")}}, func(string) error {
			ready = true
			return errors.New("test stopped an unexpected bootstrap")
		})
	if err == nil || !strings.Contains(err.Error(), bridgeVersion) || ready {
		t.Fatalf("handshake error = %v, URL announced = %t", err, ready)
	}
}

func TestAuditedExecOnTheWire(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		call       func(*audit.Runner, context.Context) (audit.Result, error)
	}{
		{"argv", `{"op":"exec","id":1,"args":{"argv":["printf","one argument"]}}`, func(r *audit.Runner, ctx context.Context) (audit.Result, error) {
			return r.Run(ctx, panelHostID, "test", shellx.Cmd("printf", "one argument"))
		}},
		{"line", `{"op":"exec","id":1,"args":{"line":"cat | wc -c"}}`, func(r *audit.Runner, ctx context.Context) (audit.Result, error) {
			return r.RunLine(ctx, panelHostID, "test", "cat | wc -c")
		}},
		{"stdin", `{"op":"exec","id":1,"args":{"line":"cat","stdin":"aW5wdXQ="}}`, func(r *audit.Runner, ctx context.Context) (audit.Result, error) {
			return r.RunInput(ctx, panelHostID, "test", "cat", []byte("input"))
		}},
		{"service restart", `{"op":"exec","id":1,"args":{"argv":["systemctl","restart","fixture.service"],"privilege":"systemd-unit"}}`, func(r *audit.Runner, ctx context.Context) (audit.Result, error) {
			return r.RunPrivileged(ctx, panelHostID, "services", shellx.Cmd("systemctl", "restart", "fixture.service"), conn.SystemdUnit, nil)
		}},
		{"root crontab", `{"op":"exec","id":1,"args":{"argv":["crontab","-u","root","-"],"stdin":"QGRhaWx5IHRydWUK","privilege":"root-crontab"}}`, func(r *audit.Runner, ctx context.Context) (audit.Result, error) {
			return r.RunPrivileged(ctx, panelHostID, "cron", shellx.Cmd("crontab", "-u", "root", "-"), conn.RootCrontab, []byte("@daily true\n"))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, peer := servePeer(t, bridgeVersion)
			t.Cleanup(func() { _ = peer.Close() })
			runner := audit.NewRunner(b.transportSource(), nil)
			done := make(chan error, 1)
			go func() {
				out, err := tc.call(runner, t.Context())
				if err == nil && (out.Exit != 7 || string(out.Stdout) != "out" || string(out.Stderr) != "err") {
					err = errors.New("incomplete command result")
				}
				done <- err
			}()
			_ = peer.SetReadDeadline(time.Now().Add(time.Second))
			line, err := bufio.NewReader(peer).ReadString('\n')
			if err != nil || line != tc.want+"\n" {
				t.Fatalf("request = %q, %v, want %s", line, err, tc.want)
			}
			if _, err := io.WriteString(peer, `{"op":"exec","id":1,"exit":7,"stdout":"b3V0","stderr":"ZXJy"}`+"\n"); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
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
				line, err := bufio.NewReader(peer).ReadString('\n')
				if err != nil || line != `{"op":"exec.cancel","id":1}`+"\n" {
					t.Fatalf("launcher cancellation = %q, %v", line, err)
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
				if !errors.As(err, &app) || app.Code != apperr.PanelPolicyDenied {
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

func execListContext(ctx context.Context, t *testing.T, b *bridge, peer net.Conn) <-chan error {
	t.Helper()
	result := make(chan error, 1)
	go func() {
		_, err := b.Exec(ctx, conn.ExecRequest{Argv: []string{"systemctl", "list-units"}})
		result <- err
	}()
	line, err := bufio.NewReader(peer).ReadString('\n')
	if err != nil || line != `{"op":"exec","id":1,"args":{"argv":["systemctl","list-units"]}}`+"\n" {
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
	}
	bindHost(p, b.transportSource(), nil)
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
	if got := call(testOrigin, "ServicesAct", `["panel","test.service","restart"]`); got != http.StatusNotFound {
		t.Fatalf("parent action returned HTTP %d", got)
	}
	if got := call(self, "Exec", `["panel","test.service","restart"]`); got != http.StatusNotFound {
		t.Fatalf("unknown binding returned HTTP %d", got)
	}
	if got := call(self, "ServicesAct", `["foreign","test.service","restart"]`); got != http.StatusBadRequest {
		t.Fatalf("browser-supplied host returned HTTP %d", got)
	}
	if got := call(self, "ServicesAct", `["panel","test.service","enable"]`); got != http.StatusBadRequest {
		t.Fatalf("foreign action returned HTTP %d", got)
	}

	result := make(chan int, 1)
	go func() { result <- call(self, "ServicesAct", `["panel","test.service","restart"]`) }()
	line, err := bufio.NewReader(peer).ReadString('\n')
	if err != nil || line != `{"op":"exec","id":1,"args":{"argv":["systemctl","restart","test.service"]}}`+"\n" {
		t.Fatalf("action frame %q, error %v", line, err)
	}
	if _, err := io.WriteString(peer, `{"op":"exec","id":1,"exit":0,"stdout":"","stderr":""}`+"\n"); err != nil {
		t.Fatal(err)
	}
	if got := <-result; got != http.StatusOK {
		t.Fatalf("service action returned HTTP %d", got)
	}
}

func TestSelectedAppletKeepsItsOwnBindings(t *testing.T) {
	for id := range hostBindings {
		p := &panel{module: id}
		bindHost(p, nil, specialModules[id])
		for _, name := range []string{"Exec", "AcceptHostKey", "ListServers", "SudoSetPassword", "TerminalOpen"} {
			if _, ok := p.bindings[name]; ok {
				t.Errorf("%s exposed %s", id, name)
			}
		}
		if _, ok := p.bindings["DockerList"]; ok != (id == "docker") {
			t.Errorf("DockerList in %s = %t", id, ok)
		}
	}
}

func TestOutsideModuleRefusedBeforeBootstrap(t *testing.T) {
	for _, module := range []string{"unknown", "terminal", "servers", "settings", "browser", "audit"} {
		err := Serve(t.Context(), "Host", module, testOrigin, "", "", "", nil, func(string) error {
			t.Errorf("%s announced a URL", module)
			return nil
		})
		if err == nil || err.Error() != "module unavailable in the panel" {
			t.Errorf("%s admission error = %v", module, err)
		}
	}
}
