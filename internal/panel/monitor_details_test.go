package panel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMonitorDetailsUseSelectedHost(t *testing.T) {
	b, peer := servePeer(t, bridgeVersion)
	t.Cleanup(func() { _ = peer.Close() })
	p := &panel{host: "Selected host"}
	mountMonitor(p, b.transportSource())
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("[]"))
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.callBinding(w, r, "MonitorSystemInfo")
	}()
	var request execRequest
	if err := json.NewDecoder(peer).Decode(&request); err != nil {
		t.Fatal(err)
	}
	if request.Op != "exec" || request.Action != "monitor.info" {
		t.Fatalf("unexpected monitor frame: %+v", request)
	}
	if err := json.NewEncoder(peer).Encode(map[string]any{
		"op": "exec", "id": request.ID, "exit": 0,
		"stdout": []byte("@@hostname\nselected-host\n@@uname\n6.1\nx86_64\n@@end\n"),
		"stderr": []byte{},
	}); err != nil {
		t.Fatal(err)
	}
	<-done
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"hostname":"selected-host"`) {
		t.Fatalf("system info = %d %s", w.Code, w.Body.String())
	}
}
