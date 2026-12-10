package panel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHistoryBindingSearchesFileOnSelectedHost(t *testing.T) {
	b, peer := servePeer(t, bridgeVersion)
	t.Cleanup(func() { _ = peer.Close() })
	p := &panel{host: "Selected host"}
	mountLogs(p, b.transportSource())
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(
		`[{"kind":"file","target":"/var/log/example"},{"query":"literal [match]","matchCase":true}]`,
	))
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.callBinding(w, r, "LogsSearch")
	}()
	var request struct {
		Op, Action string
		ID         uint32
		Args       map[string]any
	}
	if err := json.NewDecoder(peer).Decode(&request); err != nil {
		t.Fatal(err)
	}
	if request.Op != "exec" || request.Action != "logs.search" || len(request.Args) != 4 ||
		request.Args["kind"] != "file" || request.Args["target"] != "/var/log/example" ||
		request.Args["query"] != "literal [match]" || request.Args["matchCase"] != true {
		t.Fatalf("unexpected search frame: %+v", request)
	}
	if err := json.NewEncoder(peer).Encode(map[string]any{
		"op": "exec", "id": request.ID, "exit": 0,
		"stdout": []byte("451:literal [match]\n"), "stderr": []byte{},
	}); err != nil {
		t.Fatal(err)
	}
	<-done
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `{"number":451,"text":"literal [match]"}`) {
		t.Fatalf("history reply = %d %s", w.Code, w.Body.String())
	}
}

// An HTTP cancellation must reach the launcher before the search returns.
// The launcher may keep the search reply pending while it cancels its work.
func TestHistoryStopLeavesShortRequestIndependent(t *testing.T) {
	b, peer := servePeer(t, bridgeVersion)
	t.Cleanup(func() { _ = peer.Close() })
	p := &panel{host: "Selected host"}
	mountLogs(p, b.transportSource())

	start := func(ctx context.Context, binding, body string) <-chan *httptest.ResponseRecorder {
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			w := httptest.NewRecorder()
			p.callBinding(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)).WithContext(ctx), binding)
			done <- w
		}()
		return done
	}
	reader, writer := json.NewDecoder(peer), json.NewEncoder(peer)
	read := func(op, action string) uint32 {
		t.Helper()
		var req struct {
			Op, Action string
			ID         uint32
		}
		if err := reader.Decode(&req); err != nil || req.Op != op || req.Action != action || req.ID == 0 {
			t.Fatalf("want %s %s, got %+v (%v)", op, action, req, err)
		}
		return req.ID
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	search := start(ctx, "LogsSearch", `[{"kind":"file","target":"/log"},{"query":"match","matchCase":true}]`)
	id := read("exec", "logs.search")
	stop()
	if cancelled := read("exec.cancel", ""); cancelled != id {
		t.Fatalf("cancelled %d, want %d", cancelled, id)
	}
	page := start(t.Context(), "LogsAround", `[{"path":"/log","from":40,"count":5}]`)
	pageID := read("exec", "logs.around")
	if err := writer.Encode(map[string]any{"op": "exec", "id": pageID, "exit": 0, "stdout": []byte("page\n"), "stderr": []byte{}}); err != nil {
		t.Fatal(err)
	}
	if reply := <-page; reply.Code != http.StatusOK || !strings.Contains(reply.Body.String(), `{"number":40,"text":"page"}`) {
		t.Fatalf("page = %d %s", reply.Code, reply.Body)
	}
	if err := writer.Encode(map[string]any{"op": "exec", "id": id, "error": "cancelled"}); err != nil {
		t.Fatal(err)
	}
	<-search
}
