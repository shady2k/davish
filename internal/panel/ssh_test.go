package panel

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"testing"
	"time"

	"davish/internal/audit"
)

func TestUnwrapRemoteLine(t *testing.T) {
	for _, line := range []string{
		"",
		"systemctl status worker.service",
		"printf '%s\\n' 'a b'\ntrue",
		"printf 'escaped quote: \\' and backslash: \\\\'",
		"printf 'проверка'",
		"printf '%s' trailing\\",
	} {
		got, err := unwrapRemoteLine(audit.RemoteLine(line))
		if err != nil || got != line {
			t.Errorf("unwrap(%q) = %q, %v", line, got, err)
		}
	}
	for _, line := range []string{
		"systemctl status worker.service",
		audit.RemoteLine("true") + " && false",
		"sh -c 'false'",
	} {
		if _, err := unwrapRemoteLine(line); err == nil {
			t.Errorf("unwrapped invalid command %q", line)
		}
	}
}

func TestSSHCloseCancelsRunningCommand(t *testing.T) {
	client, server := net.Pipe()
	t.Cleanup(func() { _ = server.Close() })
	requests := make(chan bridgeRequest, 2)
	go func() {
		dec, enc := json.NewDecoder(server), json.NewEncoder(server)
		var hello json.RawMessage
		if dec.Decode(&hello) != nil {
			return
		}
		if enc.Encode(map[string]string{"op": "hello", "version": "davish-panel-v5", "hostKind": "ssh"}) != nil {
			return
		}
		for range 2 {
			var req bridgeRequest
			if dec.Decode(&req) != nil {
				return
			}
			requests <- req
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	bridge, err := authenticate(ctx, client, "launch-token")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bridge.Close() })
	failures := make(chan error, 1)
	sshClient, err := bridge.SSH(ctx, func(err error) { failures <- err })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sshClient.Close() })
	session, err := sshClient.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	if err := session.Start(audit.RemoteLine("systemctl status worker.service")); err != nil {
		t.Fatal(err)
	}
	req := nextBridgeRequest(t, ctx, requests)
	line, _ := req.Args.(map[string]any)["line"].(string)
	if req.Op != "exec" || line != "systemctl status worker.service" {
		t.Fatalf("exec = %+v", req)
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	got := nextBridgeRequest(t, ctx, requests)
	if got.Op != "exec.cancel" || got.ID != req.ID {
		t.Fatalf("cancel = %+v, original ID = %d", got, req.ID)
	}
	select {
	case err := <-failures:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("report = %v", err)
		}
	case <-ctx.Done():
		t.Fatal("SSH adapter did not report cancellation")
	}
}

func nextBridgeRequest(t *testing.T, ctx context.Context, requests <-chan bridgeRequest) bridgeRequest {
	t.Helper()
	select {
	case req := <-requests:
		return req
	case <-ctx.Done():
		t.Fatal("timed out waiting for a bridge request")
		return bridgeRequest{}
	}
}
