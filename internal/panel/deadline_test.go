package panel

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"testing/synctest"
	"time"

	"davish/internal/apperr"
	"davish/internal/audit"
	"davish/internal/conn"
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
	var count atomic.Int32
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/one/api/bindings/ServicesList" && count.Add(1) == 1 {
			ctx, cancel := context.WithDeadlineCause(r.Context(), time.Now().Add(300*time.Millisecond), context.DeadlineExceeded)
			defer cancel()
			content.ServeHTTP(w, r.WithContext(ctx))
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
		dec, enc := json.NewDecoder(peer), json.NewEncoder(peer)
		for _, want := range []struct {
			Op string
			ID uint32
		}{{execOp, 1}, {"exec.cancel", 1}, {execOp, 2}} {
			var frame struct {
				Op string
				ID uint32
			}
			if err := dec.Decode(&frame); err != nil {
				replies <- err
				return
			}
			if frame != want {
				replies <- errors.New("unexpected request during refresh")
				return
			}
		}
		for i, name := range []string{"stale.service", "fresh.service"} {
			resp := map[string]any{"op": execOp, "id": i + 1, "exit": 0, "stderr": "", "stdout": []byte(`[{"unit":"` + name + `"}]`)}
			if err := enc.Encode(resp); err != nil {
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
		b, launcher := pipeBridge(t)
		ctx := b.ctx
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
		reply := func(command, stdout string, exit int) {
			t.Helper()
			var op struct {
				Op   string
				ID   uint32
				Args execArguments
			}
			if err := dec.Decode(&op); err != nil || op.Op != execOp {
				t.Fatalf("expected audited exec, got %+v, %v", op, err)
			}
			if strings.Join(op.Args.Argv, " ") != command {
				t.Fatalf("unexpected command: %v, want %s", op.Args.Argv, command)
			}
			if command == "docker restart example" {
				// Advance the fake clock beyond the short request budget.
				time.Sleep(41 * time.Second)
				select {
				case <-finished:
					t.Fatalf("action ended while approval was pending: HTTP %d %s", rec.Code, rec.Body)
				default:
				}
			}
			if err := json.NewEncoder(launcher).Encode(map[string]any{
				"op": execOp, "id": op.ID, "exit": exit, "stdout": stdout, "stderr": "",
			}); err != nil {
				t.Fatal(err)
			}
		}
		reply("docker --version", "RG9ja2VyIHZlcnNpb24K", 0)
		reply("podman --version", "", 127)
		reply("docker restart example", "", 0)
		<-finished
		if rec.Code != http.StatusOK {
			t.Fatalf("action failed after approval: HTTP %d %s", rec.Code, rec.Body)
		}
		t.Logf("launcher replied after 41s; DockerAct returned HTTP %d", rec.Code)
	})
}

func pipeBridge(t *testing.T) (*bridge, net.Conn) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	wire, launcher := net.Pipe()
	b := &bridge{
		ctx: ctx, cancel: cancel, wire: wire,
		done: make(chan struct{}), slot: make(chan struct{}, 1),
	}
	t.Cleanup(func() {
		cancel()
		_ = wire.Close()
		_ = launcher.Close()
	})
	go b.receive(bufio.NewScanner(wire))
	return b, launcher
}

func TestSilentLauncherReleasesFiniteSlot(t *testing.T) {
	for _, tc := range []struct {
		name     string
		changing bool
		op       string
		wait     time.Duration
		want     error
	}{
		{"request cancellation", true, execOp, 0, context.Canceled},
		{"read exec deadline", false, execOp, 30 * time.Second, context.DeadlineExceeded},
		{"exec approval deadline", true, execOp, 15 * time.Minute, context.DeadlineExceeded},
		{"file approval deadline", false, "file.mkdir", 15 * time.Minute, context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				b, launcher := pipeBridge(t)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if tc.changing {
					ctx = audit.Changing(ctx)
				}
				dispatch := func(ctx context.Context, op string) <-chan error {
					done := make(chan error, 1)
					go func() {
						if op == "file.mkdir" {
							done <- (panelFilesystem{panelFiles{b}, ctx}).Mkdir("/example")
							return
						}
						_, err := b.Exec(ctx, conn.ExecRequest{Argv: []string{"systemctl", "list-units"}})
						done <- err
					}()
					return done
				}
				reader := bufio.NewReader(launcher)
				read := func(wantOp string, wantID uint32) {
					t.Helper()
					var frame struct {
						Op string
						ID uint32
					}
					line, err := reader.ReadBytes('\n')
					if err != nil {
						t.Fatalf("read %s id %d: %v", wantOp, wantID, err)
					}
					if err := json.Unmarshal(line, &frame); err != nil || frame.Op != wantOp || frame.ID != wantID {
						t.Fatalf("wanted %s id %d, got %s (%v)", wantOp, wantID, line, err)
					}
				}
				first := dispatch(ctx, tc.op)
				read(tc.op, 1)
				if tc.wait == 0 {
					cancel()
				} else {
					time.Sleep(tc.wait + time.Second)
				}
				// The launcher never sends a final response for request 1.
				_ = launcher.SetReadDeadline(time.Now().Add(time.Second))
				if tc.op == execOp {
					read("exec.cancel", 1)
				}
				synctest.Wait()
				select {
				case err := <-first:
					if !errors.Is(err, tc.want) {
						t.Fatalf("first request: got %v, want %v", err, tc.want)
					}
				default:
					t.Fatal("first request is still waiting for the launcher")
				}
				second := dispatch(t.Context(), execOp)
				read("exec", 2)
				if err := json.NewEncoder(launcher).Encode(map[string]any{"op": execOp, "id": 2, "exit": 0, "stdout": "", "stderr": ""}); err != nil {
					t.Fatal(err)
				}
				if err := <-second; err != nil {
					t.Fatalf("next short request: %v", err)
				}
				t.Logf("request 1 returned %v; request 2 succeeded on the same wire", tc.want)
			})
		})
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
