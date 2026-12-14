package panel

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

func TestFollowLogsDeliversDataAndCancelsByID(t *testing.T) {
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	client, server := net.Pipe()
	t.Cleanup(func() { _ = server.Close() })
	requests := make(chan bridgeRequest, 2)
	go func() {
		dec, enc := json.NewDecoder(server), json.NewEncoder(server)
		var hello bridgeRequest
		if dec.Decode(&hello) != nil || enc.Encode(map[string]string{
			"op": "hello", "version": wireVersion, "hostKind": "ssh",
		}) != nil {
			return
		}
		var open bridgeRequest
		if dec.Decode(&open) != nil {
			return
		}
		requests <- open
		if enc.Encode(struct {
			ID uint32 `json:"id"`
			streamFrame
		}{open.ID, streamFrame{Op: "stream.data", Data: []byte("proof\n")}}) != nil {
			return
		}
		var cancel bridgeRequest
		if dec.Decode(&cancel) == nil {
			requests <- cancel
		}
	}()
	bridge, err := authenticate(ctx, client, "launch-token")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bridge.Close() })
	err = bridge.FollowLogs(ctx, "journal", "sample.service", false, func(data []byte) error {
		if string(data) != "proof\n" {
			t.Errorf("wrong stream data: %q", data)
		}
		return io.ErrClosedPipe
	})
	if !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("follow error = %v", err)
	}
	want := []string{"stream.open", "stream.cancel"}
	var id uint32
	for i, op := range want {
		select {
		case req := <-requests:
			if i == 0 {
				id = req.ID
			}
			if req.Op != op || req.ID == 0 || req.ID != id {
				t.Fatalf("got %s/%d, want %s/%d", req.Op, req.ID, op, id)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}

func TestBridgeDeadlineCancelsExecAndLogStream(t *testing.T) {
	cases := []struct {
		op, cancel string
		run        func(context.Context, *Bridge) error
	}{
		{"exec", "exec.cancel", func(ctx context.Context, bridge *Bridge) error {
			_, err := bridge.execCommand(ctx, "true", nil, "")
			return err
		}},
		{"stream.open", "stream.cancel", func(ctx context.Context, bridge *Bridge) error {
			return bridge.FollowLogs(ctx, "journal", "sample.service", false, func([]byte) error { return nil })
		}},
	}
	for _, tc := range cases {
		t.Run(tc.op, func(t *testing.T) {
			ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
			defer stop()
			client, server := net.Pipe()
			t.Cleanup(func() { _ = server.Close() })
			requests := make(chan bridgeRequest, 2)
			go func() {
				dec, enc := json.NewDecoder(server), json.NewEncoder(server)
				var hello bridgeRequest
				if dec.Decode(&hello) != nil || enc.Encode(map[string]string{
					"op": "hello", "version": wireVersion, "hostKind": "ssh",
				}) != nil {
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
			bridge, err := authenticate(ctx, client, "launch-token")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = bridge.Close() })
			deadline, cancel := context.WithTimeout(ctx, time.Second)
			defer cancel()
			if err := tc.run(deadline, bridge); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("%s = %v, want deadline exceeded", tc.op, err)
			}
			open := nextBridgeRequest(ctx, t, requests)
			cancelRequest := nextBridgeRequest(ctx, t, requests)
			if open.Op != tc.op || cancelRequest.Op != tc.cancel || open.ID == 0 || cancelRequest.ID != open.ID {
				t.Fatalf("sent %+v and %+v, want %s and %s on the same nonzero ID", open, cancelRequest, tc.op, tc.cancel)
			}
		})
	}
}
