package app

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"davish/internal/apperr"
	"davish/internal/diag"
	"davish/internal/panel"
	"davish/internal/sysmon"
)

func TestPanelRefusesLocalMonitorDetailAndDesktopActions(t *testing.T) {
	// A nil bridge also proves these calls do not reach a host operation.
	host := panelHost{module: "monitor", serverID: sysmon.LocalID}
	for _, method := range []string{
		"MonitorProcesses", "MonitorGPUProcesses", "MonitorSystemInfo",
		"TerminalOpen", "TransferPickFiles", "OllamaConnect",
	} {
		_, err := host.call(context.Background(), method, []json.RawMessage{})
		var refusal *apperr.Error
		if !errors.As(err, &refusal) || refusal.Code != apperr.PlatformUnsupported {
			t.Errorf("%s: want an explicit refusal, got %v", method, err)
		}
	}
}

func TestPanelFilesRefuseAlternateWritesAndUnboundHost(t *testing.T) {
	host := panelHost{module: "files", serverID: "panel"}
	for _, method := range []string{"FilesWrite", "FilesSaveAsRoot", "FilesRemove", "TransferUpload", "SFTPOpenFile"} {
		if _, err := host.call(t.Context(), method, nil); err == nil {
			t.Errorf("alternate write %s was admitted", method)
		}
	}
	_, err := host.call(t.Context(), "FilesMkdir", []json.RawMessage{
		json.RawMessage(`"different-host"`), json.RawMessage(`"/tmp/panel-proof"`),
	})
	var refusal *apperr.Error
	if !errors.As(err, &refusal) || refusal.Code != apperr.InvalidInput {
		t.Fatalf("unbound host: want invalid-input refusal, got %v", err)
	}
}

type panelTestRequest struct {
	ID   uint32 `json:"id"`
	Op   string `json:"op"`
	Kind string `json:"kind"`
}

func panelTestSocket(t *testing.T, reply func(panelTestRequest) map[string]any) *panel.Bridge {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("panel bridge requires a Unix socket with POSIX permissions")
	}
	dir, err := os.MkdirTemp("", "davish-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "p.sock")
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	if err := os.Chmod(socket, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	t.Cleanup(func() {
		_ = listener.Close()
		<-done
	})
	go func() {
		defer close(done)
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		dec, enc := json.NewDecoder(conn), json.NewEncoder(conn)
		var req panelTestRequest
		if dec.Decode(&req) != nil || req.Op != "hello" ||
			enc.Encode(map[string]string{"op": "hello", "version": "davish-panel-v5", "hostKind": "ssh"}) != nil {
			return
		}
		for {
			req = panelTestRequest{}
			if dec.Decode(&req) != nil {
				return
			}
			if response := reply(req); response != nil {
				if _, ok := response["id"]; !ok {
					response["id"] = req.ID
				}
				if enc.Encode(response) != nil {
					return
				}
			}
		}
	}()
	bridge, err := panel.Dial(t.Context(), socket, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bridge.Close() })
	return bridge
}

func TestPanelSSHPolicyDenialReachesBinding(t *testing.T) {
	bridge := panelTestSocket(t, func(req panelTestRequest) map[string]any {
		return map[string]any{"op": req.Op, "error": "policy_denied"}
	})
	host := panelHost{module: "services", serverID: "panel", bridge: bridge}
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/bindings/ServicesList", strings.NewReader(`["panel"]`))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	host.serveRequest(w, r)
	var failure struct{ Code string }
	if err := json.Unmarshal(w.Body.Bytes(), &failure); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusBadGateway || failure.Code != "policy_denied" {
		t.Fatalf("ServicesList = %d %s, want policy_denied", w.Code, w.Body)
	}
}

func TestPanelFilesBindingsUseOnlyHostFileOperations(t *testing.T) {
	cases := []struct{ method, args, op, kind string }{
		{"FilesHome", `["panel"]`, "file.home", ""},
		{"FilesList", `["panel","/data"]`, "file.list", ""},
		{"FilesStat", `["panel","/data/f"]`, "file.stat", ""},
		{"FilesRead", `["panel","/data/f"]`, "file.read", ""},
		{"FilesSave", `["panel","/data/f","YQ==",{"version":"1:2:` + strings.Repeat("a", 64) + `"}]`, "file.write", ""},
		{"FilesMkdir", `["panel","/data/d"]`, "file.mkdir", ""},
		{"FilesCreate", `["panel","/data/f"]`, "file.write", ""},
		{"FilesRename", `["panel","/data/f","/data/g"]`, "file.rename", ""},
		{"FilesAccess", `["panel","/data/f"]`, "file.access", ""},
		{"FilesDownload", `["panel","/data/f"]`, "stream.open", "file.download"},
	}
	for _, tc := range cases {
		t.Run(tc.method, func(t *testing.T) {
			bridge := panelTestSocket(t, func(req panelTestRequest) map[string]any {
				if req.Op != tc.op || req.Kind != tc.kind {
					t.Errorf("%s emitted %s (%s), want %s (%s)", tc.method, req.Op, req.Kind, tc.op, tc.kind)
				}
				return map[string]any{"op": req.Op, "error": "policy_denied"}
			})
			host := panelHost{module: "files", serverID: "panel", bridge: bridge}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			var args []json.RawMessage
			if err := json.Unmarshal([]byte(tc.args), &args); err != nil {
				t.Fatal(err)
			}
			if _, err := host.call(ctx, tc.method, args); !errors.Is(err, panel.Failure("policy_denied")) {
				t.Fatalf("%s = %v, want refusal from %s", tc.method, err, tc.op)
			}
		})
	}
}

func TestPanelDiagKeepsReportAfterCommandTimeout(t *testing.T) {
	// Delay the next command's reply until the timed-out command has sent
	// exec.cancel. The binding request stays alive throughout the diagnosis.
	var commands int
	var cancelled, next uint32
	bridge := panelTestSocket(t, func(req panelTestRequest) map[string]any {
		switch req.Op {
		case "exec":
			commands++
			switch commands {
			case 1:
				return map[string]any{"op": "exec", "stdout": []byte("davish-ok\n")}
			case 2:
				cancelled = req.ID
			case 3:
				if cancelled != 0 {
					next = req.ID
					return nil
				}
				return map[string]any{"op": "exec", "stdout": []byte("0\n")}
			}
		case "exec.cancel":
			if req.ID != cancelled {
				t.Errorf("cancelled command %d, want %d", req.ID, cancelled)
			}
			cancelled = 0
			if next != 0 {
				return map[string]any{"op": "exec", "id": next, "stdout": []byte("0\n")}
			}
		}
		return nil
	})
	host := panelHost{module: "files", serverID: "panel", bridge: bridge}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	value, err := host.call(ctx, "DiagRun", []json.RawMessage{json.RawMessage(`"panel"`)})
	report, ok := value.(diag.Report)
	if err != nil || !ok || len(report.Steps) != 3 || report.Steps[1].OK ||
		!strings.HasPrefix(report.Steps[1].Detail, "CMD_TIMEOUT:") || !report.Steps[2].OK {
		t.Fatalf("DiagRun = %+v, %v, want a report with the ss timeout and successful docker check", value, err)
	}
}
