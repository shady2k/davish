package panel

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"testing/fstest"
	"time"
)

func TestBridgeServesOnePanelAndStopsWithItsParent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix socket permissions are required")
	}
	dir, err := os.MkdirTemp("", "davish-panel-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "bridge.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close() //nolint:errcheck,gosec // test listener
	if err := os.Chmod(socket, 0o600); err != nil {
		t.Fatal(err)
	}
	var nonce [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		t.Fatal(err)
	}
	token := hex.EncodeToString(nonce[:])
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ready := make(chan string, 1)
	done := make(chan error, 1)
	go func() {
		done <- ServeBridge(ctx, "fixed-host", services, socket, token, fstest.MapFS{
			"panel-messages.json": {Data: []byte(`{"en":{"title":"Services"}}`)},
		}, func(url string) error {
			ready <- url
			return nil
		})
	}()
	if err := listener.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	parent, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close() //nolint:errcheck,gosec // test connection
	if err := parent.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(parent)
	var hello struct {
		Op      string
		Version int
		Token   string
	}
	if err := dec.Decode(&hello); err != nil || hello.Op != "hello" || hello.Version != 1 || hello.Token != token {
		t.Fatal("unexpected bridge greeting")
	}
	if _, err := parent.Write([]byte("{\"op\":\"hello\",\"version\":1}\n")); err != nil {
		t.Fatal(err)
	}
	var pageURL string
	select {
	case pageURL = <-ready:
	case err := <-done:
		t.Fatalf("panel unavailable: %v", err)
	case <-ctx.Done():
		t.Fatal("no readiness URL")
	}
	client := &http.Client{Timeout: 5 * time.Second}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		body   []byte
		status int
		err    error
	}
	completed := make(chan result, 1)
	go func() {
		response, err := client.Do(request)
		if err != nil {
			completed <- result{err: err}
			return
		}
		defer response.Body.Close() //nolint:errcheck // test response
		body, err := io.ReadAll(response.Body)
		completed <- result{body, response.StatusCode, err}
	}()
	var op map[string]string
	if err := dec.Decode(&op); err != nil || len(op) != 1 || op["op"] != "services.list" {
		t.Fatal("unexpected bridge operation")
	}
	reply := `{"op":"services.list","status":"ok","units":[{"name":"bridge.service","load":"loaded","active":"active","sub":"running","description":"Fixture"}]}`
	if _, err := parent.Write([]byte(reply + "\n")); err != nil {
		t.Fatal(err)
	}
	list := <-completed
	if list.err != nil || list.status != http.StatusOK || !bytes.Contains(list.body, []byte("bridge.service")) {
		t.Fatalf("service page status %d, error %v", list.status, list.err)
	}
	if err := parent.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("panel did not stop when the parent connection closed")
	}
}

func TestBridgeRejectsMalformedResponses(t *testing.T) {
	for _, bad := range []string{
		`{"op":"services.list","status":"ok","units":[],"server":"other"}`,
		`{"op":"services.list","Status":"ok","units":[]}`,
		`{"op":"services.list","status":"ok","units":[{"name":"one.service","Load":"loaded","active":"","sub":"","description":""}]}`,
		`{"op":"services.list","status":"ok","units":[{"name":"unit.service"}]}`,
		`{"op":"services.list","status":"ok"}`,
		`{"op":"exec","status":"ok","units":[]}`,
		`{"op":"services.list","status":"ok","units":[]} {}`,
	} {
		ctx, cancel := context.WithCancel(t.Context())
		b := bridge{ctx: ctx, cancel: cancel}
		if _, err := b.listResult([]byte(bad)); err == nil || ctx.Err() == nil {
			t.Errorf("malformed frame accepted: %s", bad)
		}
		cancel()
	}
}
