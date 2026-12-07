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
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func TestBridgeServesOnePanelAndStopsWithItsParent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix socket permissions are required")
	}
	const jsonOutput = `[
		{"unit":"z.service","load":"loaded","active":"active","sub":"running","description":"Last"},
		{"unit":"ghost.service","load":"not-found","active":"inactive","sub":"dead"},
		{"unit":"a.service","load":"loaded","active":"active","sub":"running","description":"First"}
	]`
	const plainOutput = "z.service loaded active running Last\nghost.service not-found inactive dead\na.service loaded active running First\n"
	for _, tc := range []struct {
		name                 string
		replies              []bridgeFixture
		first, last, omitted string
	}{
		{"json", []bridgeFixture{{"json", "ok", 0, jsonOutput}}, "a.service", "z.service", "ghost.service"},
		{"plain fallback", []bridgeFixture{{"json", "ok", 0, plainOutput}, {"plain", "ok", 0, plainOutput}}, "a.service", "z.service", "ghost.service"},
		{"tool missing", []bridgeFixture{{"json", "ok", 127, ""}}, "Systemctl missing", "", ""},
		{"connection unavailable", []bridgeFixture{{"json", "unavailable", 0, ""}}, "Connection unavailable", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := serveBridgeFixture(t, tc.replies)
			first := strings.Index(body, tc.first)
			if first < 0 || (tc.last != "" && strings.Index(body, tc.last) <= first) ||
				(tc.omitted != "" && strings.Contains(body, tc.omitted)) {
				t.Fatalf("unexpected panel body: %s", body)
			}
		})
	}
}

type bridgeFixture struct {
	format, status string
	exit           int
	stdout         string
}

func serveBridgeFixture(t *testing.T, replies []bridgeFixture) string {
	t.Helper()
	const origin = "wails://localhost"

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
		done <- ServeBridge(ctx, "fixed-host", services, origin, socket, token, fstest.MapFS{
			"panel-messages.json": {Data: []byte(`{"en":{"title":"Services","toolMissing":"Systemctl missing","unavailable":"Connection unavailable"}}`)},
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
	if err := dec.Decode(&hello); err != nil || hello.Op != "hello" || hello.Version != 2 || hello.Token != token {
		t.Fatal("unexpected bridge greeting")
	}
	if _, err := parent.Write([]byte("{\"op\":\"hello\",\"version\":2}\n")); err != nil {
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
		csp    string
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
		completed <- result{body, response.Header.Get("Content-Security-Policy"), response.StatusCode, err}
	}()
	for _, fixture := range replies {
		var op map[string]string
		if err := dec.Decode(&op); err != nil || len(op) != 2 ||
			op["op"] != "services.list" || op["format"] != fixture.format {
			t.Fatalf("unexpected bridge operation for format %q: %v", fixture.format, err)
		}
		reply := struct {
			Op     string `json:"op"`
			Status string `json:"status"`
			Exit   int    `json:"exit"`
			Stdout string `json:"stdout"`
		}{"services.list", fixture.status, fixture.exit, fixture.stdout}
		if err := json.NewEncoder(parent).Encode(reply); err != nil {
			t.Fatal(err)
		}
	}
	list := <-completed
	if list.err != nil || list.status != http.StatusOK ||
		!strings.Contains(list.csp, "frame-ancestors "+origin+";") ||
		!bytes.Contains(list.body, []byte("fixed-host")) {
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
	return string(list.body)
}

func TestBridgeRejectsMalformedResponses(t *testing.T) {
	for _, bad := range []string{
		`{"op":"services.list","status":"ok","exit":0,"stdout":"","server":"other"}`,
		`{"op":"services.list","Status":"ok","exit":0,"stdout":""}`,
		`{"op":"services.list","status":"ok","exit":null,"stdout":""}`,
		`{"op":"services.list","status":"ok","exit":0,"stdout":null}`,
		`{"op":"services.list","status":"ok","exit":256,"stdout":""}`,
		`{"op":"services.list","status":"ok","exit":0}`,
		`{"op":"services.list","status":"unavailable","exit":0,"stdout":"unexpected"}`,
		`{"op":"exec","status":"ok","exit":0,"stdout":""}`,
		`{"op":"services.list","status":"ok","exit":0,"stdout":""} {}`,
	} {
		ctx, cancel := context.WithCancel(t.Context())
		b := bridge{ctx: ctx, cancel: cancel}
		if _, err := b.listResult([]byte(bad)); err == nil || ctx.Err() == nil {
			t.Errorf("malformed frame accepted: %s", bad)
		}
		cancel()
	}
}
