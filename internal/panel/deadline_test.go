package panel

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"testing/synctest"
	"time"

	"davish/internal/apperr"
	"davish/internal/svc"
)

func TestHTTPDeadlineDiscardsLateReplyAndAllowsRefresh(t *testing.T) {
	b, peer := servePeer(t, bridgeVersion)
	t.Cleanup(func() { _ = peer.Close() })
	p := &panel{host: "host", module: services, origin: testOrigin}
	server := httptest.NewUnstartedServer(nil)
	server.Config.BaseContext = func(net.Listener) context.Context { return b.ctx }
	bindHost(p, b.transportSource(), nil)
	content := p.handler(server.Listener.Addr().String(), "/one/", []byte("page"), fstest.MapFS{})
	deadline := make(chan struct{})
	var count atomic.Int32
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/one/api/bindings/ServicesList" && count.Add(1) == 1 {
			ctx, cancel := context.WithDeadlineCause(r.Context(), time.Now().Add(300*time.Millisecond), context.DeadlineExceeded)
			defer cancel()
			content.ServeHTTP(w, r.WithContext(ctx))
			close(deadline)
			return
		}
		content.ServeHTTP(w, r)
	})
	server.Start()
	t.Cleanup(server.Close)
	stop := context.AfterFunc(b.ctx, server.Close)
	defer stop()

	doGet := func(path string) (*http.Response, error) {
		req, err := bindingRequest(t.Context(), server.URL+path)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Origin", server.URL)
		return server.Client().Do(req)
	}
	root, err := doGet("/one/")
	if err != nil {
		t.Fatal(err)
	}
	_ = root.Body.Close()
	replies := make(chan error, 1)
	go func() {
		reader := bufio.NewReader(peer)
		for i, name := range []string{"stale.service", "fresh.service"} {
			if _, err := reader.ReadString('\n'); err != nil {
				replies <- err
				return
			}
			<-deadline
			resp := map[string]any{"op": execOp, "id": i + 1, "exit": 0, "stderr": "", "stdout": []byte(`[{"unit":"` + name + `"}]`)}
			if err := json.NewEncoder(peer).Encode(resp); err != nil {
				replies <- err
				return
			}
		}
		replies <- nil
	}()
	res, err := doGet("/one/api/bindings/ServicesList")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close() //nolint:errcheck // test response
	var failure apperr.Error
	if err := json.NewDecoder(res.Body).Decode(&failure); err != nil || failure.Code != apperr.CmdTimeout {
		t.Fatalf("deadline status %d, payload %+v, err %v", res.StatusCode, failure, err)
	}
	res, err = doGet("/one/api/bindings/ServicesList")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close() //nolint:errcheck // test response
	var units []svc.Unit
	if err := json.NewDecoder(res.Body).Decode(&units); err != nil || len(units) != 1 || units[0].Name != "fresh.service" {
		t.Fatalf("refresh status %d, units %+v, err %v", res.StatusCode, units, err)
	}
	if err := <-replies; err != nil {
		t.Fatal(err)
	}
}

func TestDockerActionCanWaitForLauncherApproval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		wire, launcher := net.Pipe()
		defer func() {
			cancel()
			_ = wire.Close()
			_ = launcher.Close()
		}()
		b := &bridge{
			ctx: ctx, cancel: cancel, wire: wire, frames: make(chan []byte, 1),
			done: make(chan struct{}), slot: make(chan struct{}, 1),
		}
		go b.receive(bufio.NewScanner(wire))
		p := &panel{module: "docker"}
		bindHost(p, b.transportSource(), nil)
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/", strings.NewReader(`["panel","example","restart"]`))
		rec := httptest.NewRecorder()
		finished := make(chan struct{})
		go func() {
			defer close(finished)
			p.callBinding(rec, req, "DockerAct")
		}()

		dec := json.NewDecoder(launcher)
		reply := func(stdout string, wantAction bool) {
			t.Helper()
			var op struct {
				Op   string
				ID   uint32
				Args execArguments
			}
			if err := dec.Decode(&op); err != nil || op.Op != execOp {
				t.Fatalf("expected audited exec, got %+v, %v", op, err)
			}
			if wantAction {
				if strings.Join(op.Args.Argv, " ") != "docker restart example" {
					t.Fatalf("unexpected command: %v", op.Args.Argv)
				}
				// Advance the fake clock beyond both former deadlines.
				time.Sleep(41 * time.Second)
				select {
				case <-finished:
					t.Fatalf("action ended while approval was pending: HTTP %d %s", rec.Code, rec.Body)
				default:
				}
			}
			if err := json.NewEncoder(launcher).Encode(map[string]any{
				"op": execOp, "id": op.ID, "exit": 0, "stdout": stdout, "stderr": "",
			}); err != nil {
				t.Fatal(err)
			}
		}
		reply("RG9ja2VyIHZlcnNpb24K", false)
		reply("", true)
		<-finished
		if rec.Code != http.StatusOK {
			t.Fatalf("action failed after approval: HTTP %d %s", rec.Code, rec.Body)
		}
	})
}

func TestHTTPRefreshReportsLostBridgeWhenPeerNeverReplies(t *testing.T) {
	socket, token, peers := listen(t, bridgeVersion)
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	ready := make(chan string, 1)
	stopped := make(chan error, 1)
	go func() {
		stopped <- Serve(ctx, "host", "files", testOrigin, "", socket, token,
			fstest.MapFS{"panel.html": {Data: []byte("page")}}, func(url string) error {
				ready <- url
				return nil
			})
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-stopped; err != nil {
			t.Error(err)
		}
	})
	var root string
	select {
	case root = <-ready:
	case <-ctx.Done():
		t.Fatal("panel did not start")
	}
	peer := <-peers
	t.Cleanup(func() { _ = peer.Close() })
	if err := peer.SetDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	peerDone := make(chan error, 1)
	go func() {
		reader := bufio.NewReader(peer)
		if _, err := reader.ReadString('\n'); err != nil {
			peerDone <- err
			return
		}
		// Leave the socket open without replying. A retry cannot send a
		// second operation on this finite operation slot.
		if _, err := reader.ReadByte(); err != nil {
			peerDone <- err
			return
		}
		peerDone <- errors.New("received a second operation on the same socket")
	}()

	bootstrap, err := url.Parse(root)
	if err != nil {
		t.Fatal(err)
	}
	serverOrigin := bootstrap.Scheme + "://" + bootstrap.Host
	get := func(path string, failure *apperr.Error) int {
		t.Helper()
		req, err := bindingRequest(ctx, root+path)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", serverOrigin)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("GET %q: %v", path, errors.Unwrap(err))
		}
		defer res.Body.Close() //nolint:errcheck // test response
		if failure != nil {
			if err := json.NewDecoder(res.Body).Decode(failure); err != nil {
				t.Fatalf("GET %q returned HTTP %d with invalid JSON: %v", path, res.StatusCode, err)
			}
		}
		return res.StatusCode
	}
	if status := get("", nil); status != http.StatusOK {
		t.Fatalf("bootstrap HTTP %d", status)
	}
	for _, code := range []apperr.Code{apperr.CmdTimeout, apperr.ConnNotConnected, apperr.ConnNotConnected} {
		var failure apperr.Error
		status := get("api/bindings/FilesHome", &failure)
		if status != http.StatusBadGateway || failure.Code != code {
			t.Fatalf("wanted %s, got HTTP %d with %+v", code, status, failure)
		}
		t.Logf("HTTP %d %s", status, failure.Code)
	}
	select {
	case err := <-peerDone:
		if !errors.Is(err, io.EOF) {
			t.Fatalf("peer received %v, want EOF", err)
		}
	case <-ctx.Done():
		t.Fatal("bridge socket stayed open")
	}
}

func bindingRequest(ctx context.Context, target string) (*http.Request, error) {
	if strings.HasSuffix(target, "/") {
		return http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, strings.NewReader(`["panel"]`))
	if err == nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, err
}
