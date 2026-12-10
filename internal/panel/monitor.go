package panel

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"davish/internal/apperr"
	"davish/internal/conn"
	"davish/internal/events"
	"davish/internal/localmon"
	"davish/internal/sysmon"
)

type monitorEvent struct {
	Event string `json:"event"`
	Value any    `json:"value"`
}

type monitorEvents chan monitorEvent

func (e monitorEvents) Emit(name string, payload any) {
	if name != events.SysmonTick && name != events.SysmonStatus {
		return
	}
	select {
	case e <- monitorEvent{name, payload}:
	default:
		// A slow browser keeps the freshest metric, without adding an
		// unbounded history of readings to the collector.
		select {
		case <-e:
		default:
		}
		e <- monitorEvent{name, payload}
	}
}

func mountMonitor(p *panel, source conn.TransportSource) {
	options := sysmon.Options{Transport: source}
	id := panelHostID
	if p.local {
		options.Local = localmon.New()
		id = sysmon.LocalID
	}
	stream := make(monitorEvents, 1)
	monitor := sysmon.New(nil, stream, slog.Default(), options)
	p.bindings = map[string]binding{
		"MonitorSystemInfo": stringBinding(0, func(ctx context.Context, _ []string) (any, error) {
			return monitor.SystemInfo(ctx, panelHostID)
		}),
		"MonitorProcesses": stringBinding(1, func(ctx context.Context, args []string) (any, error) {
			return monitor.Processes(ctx, panelHostID, args[0])
		}),
		"MonitorGPUProcesses": stringBinding(0, func(ctx context.Context, _ []string) (any, error) {
			return monitor.GPUProcesses(ctx, panelHostID)
		}),
	}
	var watching atomic.Bool
	p.streams = map[string]http.HandlerFunc{
		"MonitorWatch": func(w http.ResponseWriter, r *http.Request) {
			if !watching.CompareAndSwap(false, true) {
				writeJSON(w, http.StatusConflict, apperr.New(apperr.InvalidInput, "monitor already has a subscriber"))
				return
			}
			defer watching.Store(false)
			watchMonitor(w, r, monitor, stream, id)
		},
	}
}

func watchMonitor(w http.ResponseWriter, r *http.Request, monitor *sysmon.Service, stream monitorEvents, id string) {
	monitor.WatchContext(r.Context(), id)
	defer func() {
		monitor.Close()
		select {
		case <-stream:
		default:
		}
	}()

	w.Header().Set("Content-Type", "application/x-ndjson")
	response := http.NewResponseController(w)
	if err := response.Flush(); err != nil {
		return
	}
	if err := response.SetWriteDeadline(time.Time{}); err != nil {
		return
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case event := <-stream:
			if response.SetWriteDeadline(time.Now().Add(5*time.Second)) != nil ||
				json.NewEncoder(w).Encode(event) != nil || response.Flush() != nil ||
				response.SetWriteDeadline(time.Time{}) != nil {
				return
			}
		}
	}
}
