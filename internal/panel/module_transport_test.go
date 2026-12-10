package panel

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"davish/internal/apperr"
)

func TestMonitorDetailsUseBoundHost(t *testing.T) {
	b, peer := servePeer(t, bridgeVersion)
	t.Cleanup(func() { _ = peer.Close() })
	p := &panel{module: "monitor"}
	bindHost(t.Context(), p, b.transportSource(), mountMonitor)
	result := make(chan error, 1)
	go func() {
		_, err := p.bindings["MonitorSystemInfo"].call(t.Context(), []json.RawMessage{json.RawMessage(`"panel"`)})
		result <- err
	}()
	var request struct {
		Op   string
		ID   uint32
		Args execArguments
	}
	if err := json.NewDecoder(peer).Decode(&request); err != nil {
		t.Fatal(err)
	}
	if request.Op != "exec" || request.Args.Line != "sh -s" || len(request.Args.Stdin) == 0 {
		t.Fatalf("system info did not use the host transport: %s %s", request.Op, request.Args.Line)
	}
	if err := json.NewEncoder(peer).Encode(map[string]any{
		"op": request.Op, "id": request.ID, "exit": 0, "stdout": "QEBlbmQK", "stderr": "",
	}); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

func TestLocalOllamaVersionUsesBoundHost(t *testing.T) {
	b, peer := servePeer(t, bridgeVersion)
	t.Cleanup(func() { _ = peer.Close() })
	p := &panel{module: "ollama", local: true}
	bindHost(t.Context(), p, b.transportSource(), specialModules["ollama"])
	result := make(chan error, 1)
	go func() {
		value, err := p.bindings["OllamaVersion"].call(t.Context(), []json.RawMessage{
			json.RawMessage(`"panel"`), json.RawMessage(`"127.0.0.1"`), json.RawMessage(`11434`),
		})
		if err == nil && value != "0.12.3" {
			err = apperr.New(apperr.Internal, "wrong version")
		}
		result <- err
	}()
	var request struct {
		Op   string
		ID   uint32
		Args execArguments
	}
	if err := json.NewDecoder(peer).Decode(&request); err != nil {
		t.Fatal(err)
	}
	if request.Op != "exec" || !strings.Contains(request.Args.Line, "http://127.0.0.1:11434/api/version") {
		t.Fatalf("version request did not use the host transport: %s %s", request.Op, request.Args.Line)
	}
	if err := json.NewEncoder(peer).Encode(map[string]any{
		"op": request.Op, "id": request.ID, "exit": 0, "stderr": "",
		"stdout": base64.StdEncoding.EncodeToString([]byte("{\"version\":\"0.12.3\"}\n200")),
	}); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}
