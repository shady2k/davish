package panel

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"testing"
)

func TestBridgeRejectsDifferentVersion(t *testing.T) {
	client, server := net.Pipe()
	t.Cleanup(func() { _ = server.Close() })
	go func() {
		var hello bridgeRequest
		if json.NewDecoder(server).Decode(&hello) == nil {
			_ = json.NewEncoder(server).Encode(map[string]string{
				"op": "hello", "version": "davish-panel-v4", "hostKind": "ssh",
			})
		}
	}()
	if _, err := authenticate(context.Background(), client, "launch-token"); err == nil {
		t.Fatal("authenticated an incompatible launcher")
	}
}

func TestFileMutationsUseDeclaredOperations(t *testing.T) {
	client, server := net.Pipe()
	t.Cleanup(func() { _ = server.Close() })
	requests := make(chan bridgeRequest, 2)
	serverErrors := make(chan error, 1)
	go func() {
		dec, enc := json.NewDecoder(server), json.NewEncoder(server)
		var hello map[string]string
		if err := dec.Decode(&hello); err != nil {
			serverErrors <- err
			return
		}
		if err := enc.Encode(map[string]string{
			"op": "hello", "version": "davish-panel-v6", "hostKind": "ssh",
		}); err != nil {
			serverErrors <- err
			return
		}
		for _, reply := range []bridgeReply{
			{Value: json.RawMessage("true")}, {Error: "policy_denied"},
		} {
			var req bridgeRequest
			if err := dec.Decode(&req); err != nil {
				serverErrors <- err
				return
			}
			requests <- req
			reply.Op, reply.ID = req.Op, req.ID
			if err := enc.Encode(reply); err != nil {
				serverErrors <- err
				return
			}
		}
		serverErrors <- nil
	}()
	ctx := context.Background()
	bridge, err := authenticate(ctx, client, "launch-token")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bridge.Close() })
	if err := bridge.FilesMkdir(ctx, "/home/panel/notes"); err != nil {
		t.Fatal(err)
	}
	err = bridge.FilesRename(ctx, "/home/panel/notes", "/home/panel/archive")
	var refusal Failure
	if !errors.As(err, &refusal) || refusal != "policy_denied" {
		t.Fatalf("rename error = %v, want policy_denied", err)
	}
	if err := <-serverErrors; err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct{ op, args string }{
		{"file.mkdir", `{"path":"/home/panel/notes"}`},
		{"file.rename", `{"from":"/home/panel/notes","to":"/home/panel/archive"}`},
	} {
		req := <-requests
		args, err := json.Marshal(req.Args)
		if err != nil {
			t.Fatal(err)
		}
		if req.Op != want.op || string(args) != want.args {
			t.Fatalf("request = %s %s, want %s %s", req.Op, args, want.op, want.args)
		}
	}
}

func TestFileSaveSendsWholeVersionAndReturnsConflict(t *testing.T) {
	client, server := net.Pipe()
	t.Cleanup(func() { _ = server.Close() })
	const version = "4:1780000000123456789:3a6eb0790f39ac87c94f3856b2dd2c5d110e6811602261a9a923d3bb23adc8b7"
	request := make(chan bridgeRequest, 1)
	go func() {
		dec, enc := json.NewDecoder(server), json.NewEncoder(server)
		var hello json.RawMessage
		if dec.Decode(&hello) != nil {
			return
		}
		if enc.Encode(map[string]string{"op": "hello", "version": "davish-panel-v6", "hostKind": "ssh"}) != nil {
			return
		}
		var req bridgeRequest
		if dec.Decode(&req) != nil {
			return
		}
		request <- req
		_ = enc.Encode(bridgeReply{Op: req.Op, ID: req.ID, Error: "version_conflict"})
	}()
	ctx := context.Background()
	bridge, err := authenticate(ctx, client, "launch-token")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bridge.Close() })
	_, err = bridge.FilesSave(ctx, "/etc/example.conf", []byte("new"), "range:"+version, false)
	if !errors.Is(err, errFileVersion) {
		t.Fatalf("range save error = %v", err)
	}
	_, err = bridge.FilesSave(ctx, "/etc/example.conf", []byte("new"), version, true)
	var refusal Failure
	if !errors.As(err, &refusal) || refusal != "version_conflict" {
		t.Fatalf("save error = %v, want version_conflict", err)
	}
	req := <-request
	var args struct {
		Path   string
		Data   []byte
		Expect string
		Backup bool
	}
	raw, err := json.Marshal(req.Args)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		t.Fatal(err)
	}
	if req.Op != "file.write" || args.Path != "/etc/example.conf" ||
		string(args.Data) != "new" || args.Expect != version || !args.Backup {
		t.Fatalf("unexpected write request: %s %s", req.Op, raw)
	}
}
