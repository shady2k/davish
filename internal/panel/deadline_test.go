package panel

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"davish/internal/apperr"
	"davish/internal/audit"
	"davish/internal/svc"
)

func TestHTTPDeadlineDiscardsLateReplyAndAllowsRefresh(t *testing.T) {
	b, peer := servePeer(t, bridgeVersion)
	t.Cleanup(func() { _ = peer.Close() })
	panel := &panel{host: "host", module: services, origin: testOrigin, services: svc.New(audit.NewRunner(b, nil))}
	server := httptest.NewUnstartedServer(nil)
	server.Config.BaseContext = func(net.Listener) context.Context { return b.ctx }
	content := panel.handler(server.Listener.Addr().String(), "/one/", []byte("page"), fstest.MapFS{})
	deadline := make(chan struct{})
	var count atomic.Int32
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/one/api/services" && count.Add(1) == 1 {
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
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+path, nil)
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
		for _, name := range []string{"stale.service", "fresh.service"} {
			if _, err := reader.ReadString('\n'); err != nil {
				replies <- err
				return
			}
			<-deadline
			resp := map[string]any{"op": listUnitsOp, "exit": 0, "stderr": "", "stdout": `[{"unit":"` + name + `"}]`}
			if err := json.NewEncoder(peer).Encode(resp); err != nil {
				replies <- err
				return
			}
		}
		replies <- nil
	}()
	res, err := doGet("/one/api/services")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close() //nolint:errcheck // test response
	var failure apperr.Error
	if err := json.NewDecoder(res.Body).Decode(&failure); err != nil || failure.Code != apperr.CmdTimeout {
		t.Fatalf("deadline status %d, payload %+v, err %v", res.StatusCode, failure, err)
	}
	res, err = doGet("/one/api/services")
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
