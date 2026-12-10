package panel

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"davish/internal/apperr"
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

func mountMonitor(p *panel, bridge *bridge) {
	var options sysmon.Options
	id := "panel"
	if bridge.local {
		options.Local = localmon.New()
		id = sysmon.LocalID
	} else {
		options.Remote = bridge.openMonitor
	}
	var watching atomic.Bool
	p.streams = map[string]http.HandlerFunc{
		"MonitorWatch": func(w http.ResponseWriter, r *http.Request) {
			if !watching.CompareAndSwap(false, true) {
				writeJSON(w, http.StatusConflict, apperr.New(apperr.InvalidInput, "monitor already has a subscriber"))
				return
			}
			defer watching.Store(false)
			watchMonitor(w, r, options, id)
		},
	}
}

func watchMonitor(w http.ResponseWriter, r *http.Request, options sysmon.Options, id string) {
	stream := make(monitorEvents, 1)
	monitor := sysmon.New(nil, stream, slog.Default(), options)
	monitor.WatchContext(r.Context(), id)
	defer monitor.Close()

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

func (b *bridge) openMonitor(ctx context.Context) (io.ReadCloser, error) {
	source, err := b.openStream("monitor.sample", struct{}{})
	if err != nil {
		return nil, err
	}
	return &monitorReader{streamReader: streamReader{ctx: ctx, done: b.done, s: source}, bridge: b}, nil
}

type monitorReader struct {
	streamReader
	bridge *bridge
}

func (r *monitorReader) Close() error {
	r.bridge.cancelStream(r.s)
	return nil
}
