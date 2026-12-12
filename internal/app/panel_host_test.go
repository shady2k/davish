package app

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"davish/internal/apperr"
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
