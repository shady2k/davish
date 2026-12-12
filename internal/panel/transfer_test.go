package panel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func TestTransfersUseWireV5(t *testing.T) {
	for _, scenario := range []string{"upload", "upload truncated", "upload refused", "download"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			client, server := net.Pipe()
			defer func() { _ = server.Close() }()
			requests := make(chan bridgeRequest, 5)
			ticket := strings.Repeat("ab", 32)
			go func() {
				defer close(requests)
				dec, enc := json.NewDecoder(server), json.NewEncoder(server)
				if dec.Decode(new(json.RawMessage)) != nil || enc.Encode(map[string]string{
					"op": "hello", "version": wireVersion, "hostKind": "local",
				}) != nil {
					return
				}
				var accepted int64
				for {
					var request bridgeRequest
					if dec.Decode(&request) != nil {
						return
					}
					requests <- request
					reply := map[string]any{"op": request.Op, "id": request.ID}
					switch request.Op {
					case "stream.cancel":
						return
					case "stream.open":
						if scenario == "download" {
							reply["value"] = map[string]string{"ticket": ticket}
						} else {
							reply["accepted"] = 0
						}
					case "stream.write":
						var args struct {
							Stream uint32
							Data   []byte
						}
						raw, _ := json.Marshal(request.Args)
						if json.Unmarshal(raw, &args) != nil || args.Stream != 1 || len(args.Data) > transferChunk {
							return
						}
						accepted += int64(len(args.Data))
						reply["accepted"] = accepted
					case "stream.finish":
						if scenario == "upload refused" {
							reply["error"] = "policy_denied"
						} else {
							reply["accepted"] = accepted
						}
					}
					if enc.Encode(reply) != nil {
						return
					}
				}
			}()
			bridge, err := authenticate(ctx, client, "launch-token")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = bridge.Close() }()
			if scenario == "download" {
				got, err := bridge.FilesDownload(ctx, "/example")
				if got != ticket || err != nil {
					t.Fatalf("download = %q, %v", got, err)
				}
				if got := <-requests; got.Op != "stream.open" || got.Kind != "file.download" {
					t.Fatalf("request = %+v", got)
				}
				return
			}
			body := bytes.Repeat([]byte{'x'}, transferChunk+1)
			size := int64(len(body))
			if scenario == "upload truncated" {
				size++
			}
			var received int64
			err = bridge.FilesUpload(ctx, "/example", size, bytes.NewReader(body), func(n int64) { received = n })
			switch scenario {
			case "upload":
				if err != nil || received != size {
					t.Fatalf("upload = %d, %v", received, err)
				}
			case "upload truncated":
				if !errors.Is(err, io.ErrUnexpectedEOF) {
					t.Fatalf("upload error = %v", err)
				}
			case "upload refused":
				if !errors.Is(err, Failure("policy_denied")) {
					t.Fatalf("upload error = %v", err)
				}
			}
			if got := <-requests; got.Op != "stream.open" || got.Kind != "file.upload" {
				t.Fatalf("request = %+v", got)
			}
			if got := <-requests; got.Op != "stream.write" {
				t.Fatalf("request = %+v", got)
			}
			if scenario != "upload truncated" {
				if got := <-requests; got.Op != "stream.write" {
					t.Fatalf("request = %+v", got)
				}
				if got := <-requests; got.Op != "stream.finish" {
					t.Fatalf("request = %+v", got)
				}
			}
			if scenario != "upload" {
				if got := <-requests; got.Op != "stream.cancel" || got.ID != 1 {
					t.Fatalf("request = %+v", got)
				}
			}
		})
	}
}
