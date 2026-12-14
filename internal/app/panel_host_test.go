package app

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"davish/internal/apperr"
	"davish/internal/audit"
	"davish/internal/cron"
	"davish/internal/diag"
	"davish/internal/ollama"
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

func TestPanelWidgetsExposeHostReadsButNoActions(t *testing.T) {
	host := panelHost{module: "widgets", serverID: "panel"}
	for _, method := range []string{"ServicesList", "DockerList"} {
		_, err := host.call(t.Context(), method, nil)
		var refusal *apperr.Error
		if !errors.As(err, &refusal) || refusal.Code != apperr.InvalidInput {
			t.Errorf("%s: want admitted binding with wrong arity, got %v", method, err)
		}
	}
	for _, method := range []string{"ServicesAct", "DockerAct", "SettingsSave"} {
		_, err := host.call(t.Context(), method, nil)
		var refusal *apperr.Error
		if !errors.As(err, &refusal) || refusal.Code != apperr.PlatformUnsupported {
			t.Errorf("%s: want unsupported action, got %v", method, err)
		}
	}
}

func TestPanelFilesRefuseAlternateWritesAndUnboundHost(t *testing.T) {
	host := panelHost{module: "files", serverID: "panel"}
	for _, method := range []string{"FilesWrite", "TransferUpload", "SFTPOpenFile"} {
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
	ID   uint32          `json:"id"`
	Op   string          `json:"op"`
	Kind string          `json:"kind"`
	Args json.RawMessage `json:"args"`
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
			enc.Encode(map[string]string{"op": "hello", "version": "davish-panel-v8", "hostKind": "ssh"}) != nil {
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

func TestPanelCronEditsRootCrontabThroughProtectedExec(t *testing.T) {
	const original = "@daily /usr/bin/true\n"
	requests := make(chan panelTestRequest, 8)
	bridge := panelTestSocket(t, func(req panelTestRequest) map[string]any {
		requests <- req
		return map[string]any{"op": req.Op, "stdout": []byte(original)}
	})
	host := panelHost{module: "cron", serverID: "panel", bridge: bridge}
	change, err := json.Marshal(cron.Change{Source: cron.SourceRoot, Op: cron.OpAdd, Schedule: "@hourly", Command: "/usr/bin/true"})
	if err != nil {
		t.Fatal(err)
	}
	args := []json.RawMessage{json.RawMessage(`"panel"`), change}
	planValue, err := host.call(t.Context(), "CronPlan", args)
	if err != nil {
		t.Fatal(err)
	}
	plan := planValue.(cron.Plan)
	if !strings.HasPrefix(plan.Command, "crontab -u root -l > ") ||
		!strings.HasSuffix(plan.Command, " && crontab -u root -") || plan.Backup == "" {
		t.Fatalf("invalid backup plan: %+v", plan)
	}
	planJSON, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := host.call(t.Context(), "CronApply", append(args, planJSON)); err != nil {
		t.Fatal(err)
	}
	for i, line := range []string{"crontab -u root -l", "crontab -u root -l", plan.Command} {
		select {
		case req := <-requests:
			var frame struct {
				Line      string
				Stdin     []byte
				Privilege string
			}
			decoder := json.NewDecoder(strings.NewReader(string(req.Args)))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&frame); err != nil || req.Op != "exec" || frame.Privilege != "root" || frame.Line != line {
				t.Fatalf("unexpected protected request: %s %s (%v)", req.Op, req.Args, err)
			}
			if i == 2 && string(frame.Stdin) != original+"@hourly /usr/bin/true\n" {
				t.Fatalf("incorrect crontab stdin: %q", frame.Stdin)
			}
		default:
			t.Fatalf("protected request for %q was missing", line)
		}
	}
	if len(requests) != 0 {
		t.Fatal("the applet dispatched an extra operation")
	}
}

func TestPanelDatabasePrepareRequiresSplitPrivileges(t *testing.T) {
	root := panelRoot{serverID: "panel"}
	line, stdin, err := root.Prepare(t.Context(), "panel", "database", "pg_dump")
	var refusal *apperr.Error
	if line != "" || len(stdin) != 0 || !errors.As(err, &refusal) || refusal.Code != apperr.CmdNeedsRoot {
		t.Fatalf("Prepare = %q, %q, %v", line, stdin, err)
	}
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

func TestPanelOptionalRootReadsKeepOrdinaryView(t *testing.T) {
	for _, tc := range []struct {
		module, binding, args, stdout, stderr, visible string
	}{
		{"cron", "CronList", `["panel"]`, "@daily /usr/bin/true\n", "", `"command":"/usr/bin/true"`},
		{"security", "SecurityReport", `["panel"]`, "1000\n", "", `"asRoot":false`},
		{"services", "ServicesJournal", `["panel","demo.service"]`, "ordinary entry\n", "not seeing messages from other users", `"lines":["ordinary entry"]`},
		{"disk", "DiskOverview", `["panel","/data",""]`, "as:user\x00--files--\x0010\t/data/fixture\x00", "", `"path":"/data/fixture"`},
		{"disk", "DiskCleanups", `["panel"]`, "1000\n--logs--\n100 1\n", "", `"id":"logs"`},
		{"disk", "DiskPreview", `["panel","logs"]`, "10\t/var/log/fixture.log\x00", "", `"path":"/var/log/fixture.log"`},
		{"ollama", "OllamaFind", `["panel"]`, "#docker\nyes\n", "", `"docker":"denied"`},
	} {
		for _, refusal := range []string{"policy_denied", "cancelled"} {
			t.Run(tc.binding+"/"+refusal, func(t *testing.T) {
				root := make(chan struct{}, 1)
				bridge := panelTestSocket(t, func(req panelTestRequest) map[string]any {
					switch req.Op {
					case "file.home":
						return map[string]any{"op": req.Op, "value": "/home/panel"}
					case "file.readlink", "file.stat", "file.list":
						return map[string]any{"op": req.Op, "error": "not_found"}
					case "exec":
						frame := panelTestExecFrame(t, req)
						if frame.Privilege == "root" {
							if tc.binding == "DiskOverview" && !strings.Contains(frame.Line, "sh -c") {
								t.Errorf("root overview did not use the nested shell: %q", frame.Line)
							}
							select {
							case root <- struct{}{}:
							default:
								t.Error("extra privileged exec")
							}
							return map[string]any{"op": req.Op, "error": refusal}
						}
						if tc.module == "ollama" && !strings.Contains(frame.Line, "#docker") {
							return map[string]any{"op": req.Op, "exit": 1, "stderr": []byte("docker permission denied")}
						}
						return map[string]any{"op": req.Op, "stdout": []byte(tc.stdout), "stderr": []byte(tc.stderr)}
					default:
						t.Errorf("unexpected request %s", req.Op)
						return map[string]any{"op": req.Op, "error": "unsupported"}
					}
				})
				host := panelHost{module: tc.module, serverID: "panel", bridge: bridge, log: slog.Default()}
				if tc.module == "ollama" {
					host.useLocalOllama(t.Context())
					t.Cleanup(host.ollama.Close)
				}
				w := panelTestBinding(t, &host, tc.binding, tc.args)
				if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), tc.visible) {
					t.Fatalf("%s = %d %s, want ordinary data %s", tc.binding, w.Code, w.Body, tc.visible)
				}
				select {
				case <-root:
				default:
					t.Fatal("fixture did not exercise refusal of a privileged read")
				}
			})
		}
	}
}

func TestPanelServicesActRetriesAsRoot(t *testing.T) {
	seen := make(chan string, 2)
	bridge := panelTestSocket(t, func(req panelTestRequest) map[string]any {
		frame := panelTestExecFrame(t, req)
		if frame.Line != "systemctl restart demo.service" {
			t.Errorf("unexpected command %q", frame.Line)
		}
		select {
		case seen <- frame.Privilege:
		default:
			t.Error("extra exec")
		}
		if frame.Privilege == "" {
			return map[string]any{"op": req.Op, "exit": 1, "stderr": []byte("Interactive authentication required.")}
		}
		return map[string]any{"op": req.Op}
	})
	host := panelHost{module: "services", serverID: "panel", bridge: bridge}
	w := panelTestBinding(t, &host, "ServicesAct", `["panel","demo.service","restart"]`)
	if w.Code != http.StatusOK || len(seen) != 2 || <-seen != "" || <-seen != "root" {
		t.Fatalf("ServicesAct = %d %s, want ordinary exec followed by protected exec", w.Code, w.Body)
	}
}

func TestPanelFilesAsRootPreservesExplicitRefusal(t *testing.T) {
	for _, binding := range []string{"FilesListAsRoot", "FilesReadAsRoot", "FilesSaveAsRoot"} {
		t.Run(binding, func(t *testing.T) {
			bridge := panelTestSocket(t, func(req panelTestRequest) map[string]any {
				switch req.Op {
				case "file.home":
					return map[string]any{"op": req.Op, "value": "/home/panel"}
				case "file.stat", "file.lstat":
					var arg struct{ Path string }
					if err := json.Unmarshal(req.Args, &arg); err != nil {
						t.Errorf("invalid stat request: %v", err)
					}
					mode := uint32(0o40755)
					if arg.Path == "/data/fixture" {
						mode = 0o100600
					}
					meta := panel.FileMetadata{Path: arg.Path, Mode: mode}
					return map[string]any{"op": req.Op, "value": meta}
				}
				frame := panelTestExecFrame(t, req)
				if frame.Privilege != "root" || !strings.Contains(frame.Line, "/data/fixture") || (binding == "FilesSaveAsRoot" && string(frame.Stdin) != "saved") {
					t.Errorf("unexpected protected files request: %+v", frame)
				}
				return map[string]any{"op": req.Op, "error": "policy_denied"}
			})
			host := panelHost{module: "files", serverID: "panel", bridge: bridge, log: slog.Default()}
			args := `["panel","/data/fixture"]`
			if binding == "FilesSaveAsRoot" {
				plan := panelTestBinding(t, &host, "FilesPlanSaveAsRoot", `["panel","/data/fixture",{}]`)
				if plan.Code != http.StatusOK {
					t.Fatalf("FilesPlanSaveAsRoot = %d %s", plan.Code, plan.Body)
				}
				args = `["panel","/data/fixture","c2F2ZWQ=",{},` + strings.TrimSpace(plan.Body.String()) + `]`
			}
			w := panelTestBinding(t, &host, binding, args)
			if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), `"code":"policy_denied"`) {
				t.Fatalf("%s = %d %s, want explicit policy refusal", binding, w.Code, w.Body)
			}
		})
	}
}

func panelTestBinding(t *testing.T, host *panelHost, binding, args string) *httptest.ResponseRecorder {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/bindings/"+binding, strings.NewReader(args))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	host.serveRequest(w, r)
	return w
}

type panelTestCommand struct {
	Line, Privilege string
	Stdin           []byte
}

func panelTestExecFrame(t *testing.T, req panelTestRequest) panelTestCommand {
	t.Helper()
	var frame panelTestCommand
	if err := json.Unmarshal(req.Args, &frame); err != nil || req.Op != "exec" {
		t.Errorf("unexpected request: %s %s (%v)", req.Op, req.Args, err)
	}
	return frame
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

func TestPanelOllamaVersionUsesLocalService(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/version" {
			t.Errorf("Ollama path = %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"version":"test-local"}`))
	}))
	defer server.Close()
	_, portRaw, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portRaw)
	if err != nil {
		t.Fatal(err)
	}
	host := panelHost{module: "ollama", serverID: "panel"}
	host.ollama = ollama.New(nil, nil, audit.New(panelDiscardEvents{}), panelDiscardEvents{}, ollama.Options{Dial: host.dialLocalOllama})
	defer host.ollama.Close()
	request := func(id string) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal([]any{id, "127.0.0.1", port})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/bindings/OllamaVersion", strings.NewReader(string(body)))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		host.serveRequest(w, r)
		return w
	}
	if response := request("panel"); response.Code != http.StatusOK || strings.TrimSpace(response.Body.String()) != `"test-local"` {
		t.Fatalf("local Ollama version = %d %s", response.Code, response.Body)
	}
	if response := request("different-host"); response.Code != http.StatusBadGateway {
		t.Fatalf("unbound host version = %d %s", response.Code, response.Body)
	}
	host.ollama = nil
	if response := request("panel"); response.Code != http.StatusBadGateway {
		t.Fatalf("remote Ollama version = %d %s", response.Code, response.Body)
	}
}

func TestPanelFilesForwardsSearchAndVersionedRemoval(t *testing.T) {
	bridge := panelTestSocket(t, func(req panelTestRequest) map[string]any {
		switch req.Op {
		case "file.search":
			return map[string]any{"op": req.Op, "value": map[string]any{
				"hits": []map[string]string{{"path": "/fixture/notes.txt"}},
			}}
		case "file.planRemove":
			return map[string]any{"op": req.Op, "value": map[string]any{
				"file":    map[string]any{"path": "/fixture/notes.txt", "mode": 0o100600},
				"version": strings.Repeat("a", 64), "nonEmpty": false,
			}}
		case "file.remove":
			var args struct{ Path, Version string }
			if err := json.Unmarshal(req.Args, &args); err != nil || (args.Path != "/fixture/notes.txt" && args.Path != "/fixture/locked.txt") || args.Version != strings.Repeat("a", 64) {
				t.Errorf("remove args = %+v, %v", args, err)
			}
			if args.Path == "/fixture/locked.txt" {
				return map[string]any{"op": req.Op, "error": "permission_denied"}
			}
			return map[string]any{"op": req.Op, "error": "version_conflict"}
		default:
			t.Errorf("unexpected operation %s", req.Op)
			return map[string]any{"op": req.Op, "error": "unsupported_operation"}
		}
	})
	host := panelHost{module: "files", serverID: "panel", bridge: bridge}
	for _, tc := range []struct {
		method, body, want string
		status             int
	}{
		{"FilesSearch", `["panel",{"dir":"/fixture","query":"notes","mode":"name","matchCase":false},"query"]`, `"path":"/fixture/notes.txt"`, http.StatusOK},
		{"FilesPlanRemove", `["panel","/fixture/notes.txt"]`, strings.Repeat("a", 64), http.StatusOK},
		{"FilesRemove", `["panel","/fixture/notes.txt","` + strings.Repeat("a", 64) + `"]`, "FS_STALE", http.StatusBadGateway},
		{"FilesRemove", `["panel","/fixture/locked.txt","` + strings.Repeat("a", 64) + `"]`, "delete_permission_denied", http.StatusBadGateway},
	} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/bindings/"+tc.method, strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		host.serveRequest(w, r)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.want) {
			t.Errorf("%s = %d %s", tc.method, w.Code, w.Body)
		}
	}
}
