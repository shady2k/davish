package panel

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"davish/internal/apperr"
	"davish/internal/conn"
)

func TestBridgeFrameBoundary(t *testing.T) {
	const limit = 4 << 20
	for _, size := range []int{limit - 1, limit, limit + 1} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			b, peer := servePeer(t, bridgeVersion)
			t.Cleanup(func() { _ = peer.Close() })
			done := make(chan error, 1)
			go func() {
				_, err := b.Exec(t.Context(), conn.ExecRequest{Argv: []string{"true"}})
				done <- err
			}()
			var request struct{ ID uint32 }
			if err := json.NewDecoder(peer).Decode(&request); err != nil {
				t.Fatal(err)
			}
			reply := fmt.Sprintf(`{"op":"exec","id":%d,"exit":0,"stdout":"","stderr":""}`, request.ID)
			// JSON permits trailing spaces before the frame delimiter.
			_, writeErr := io.WriteString(peer, reply+strings.Repeat(" ", size-len(reply)-1)+"\n")
			err := <-done
			if size <= limit {
				if writeErr != nil || err != nil {
					t.Fatalf("frame within limit: write = %v, reply = %v", writeErr, err)
				}
				return
			}
			var appErr *apperr.Error
			if !errors.As(err, &appErr) || appErr.Code != apperr.ConnNotConnected {
				t.Fatalf("oversized frame returned %v", err)
			}
		})
	}
}
