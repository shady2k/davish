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
