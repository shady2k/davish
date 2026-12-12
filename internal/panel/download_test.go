package panel

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestFilesDownloadPreparesOneStreamOnTheBoundSocket(t *testing.T) {
	b, peer := servePeer(t, bridgeVersion)
	t.Cleanup(func() { _ = peer.Close() })
	const host = "127.0.0.1:7788"
	const root = "http://" + host + "/one/"
	p := &panel{host: "Selected host", module: "files", origin: testOrigin}
	bindHost(p, b.transportSource(), nil)
	handler := p.handler(host, "/one/", []byte("<html>panel"), fstest.MapFS{})
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, root, nil))

	call := func(method, path, origin, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, root+"api/bindings/"+path, strings.NewReader(body))
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		handler.ServeHTTP(w, r)
		return w
	}
	const binding = "FilesDownload"
	const args = `["/files/large.bin"]`
	const self = "http://" + host
	if got := call(http.MethodPost, binding, testOrigin, args).Code; got != http.StatusNotFound {
		t.Fatalf("foreign-origin preparation = %d", got)
	}
	if got := call(http.MethodGet, binding+"/ticket", self, "").Code; got == http.StatusOK {
		t.Fatal("the browser redeemed a panel download through GET")
	}
	finished := make(chan *httptest.ResponseRecorder, 1)
	go func() { finished <- call(http.MethodPost, binding, self, args) }()
	expected := `{"op":"stream.open","id":1,"kind":"file.download","args":{"path":"/files/large.bin"}}` + "\n"
	socket := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(peer).ReadString('\n')
		socket <- line
	}()
	select {
	case early := <-finished:
		t.Fatalf("download answered before preparing a host stream: %d %s", early.Code, early.Body)
	case line := <-socket:
		if line != expected {
			t.Fatalf("download request = %q, want %q", line, expected)
		}
	}
	ticket := strings.Repeat("a", 64)
	if _, err := fmt.Fprintf(peer, `{"op":"stream.open","id":1,"value":{"ticket":%q}}`+"\n", ticket); err != nil {
		t.Fatal(err)
	}
	result := <-finished
	if result.Code != http.StatusOK || strings.TrimSpace(result.Body.String()) != `{"ticket":"`+ticket+`"}` {
		t.Fatalf("download preparation = %d %s", result.Code, result.Body)
	}
}

func TestCancelledDownloadPreparationCancelsSameStream(t *testing.T) {
	b, peer := servePeer(t, bridgeVersion)
	t.Cleanup(func() { _ = peer.Close() })
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := b.PrepareDownload(ctx, "/files/large.bin")
		result <- err
	}()
	frames := bufio.NewReader(peer)
	if first, err := frames.ReadString('\n'); err != nil || !strings.Contains(first, `"id":1,"kind":"file.download"`) {
		t.Fatalf("open = %q (%v)", first, err)
	}
	cancel()
	if line, err := frames.ReadString('\n'); err != nil || line != `{"op":"stream.cancel","id":1}`+"\n" {
		t.Fatalf("cancel = %q (%v)", line, err)
	}
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("prepare error = %v", err)
	}
}
