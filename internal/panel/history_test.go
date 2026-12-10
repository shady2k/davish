package panel

import (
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
