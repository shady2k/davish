package panel

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"davish/internal/apperr"
	"davish/internal/conn"
	"davish/internal/logs"
)

type followArgs struct {
	Kind   string `json:"kind"`
	Target string `json:"target"`
	AsRoot bool   `json:"asRoot"`
}

func mountLogs(p *panel, source conn.TransportSource) {
	service := logs.NewWithTransport(source)
	p.streams = map[string]http.HandlerFunc{
		"LogsFollow": func(w http.ResponseWriter, r *http.Request) {
			followLogs(w, r, service, panelHostID)
		},
	}
}

func followLogs(w http.ResponseWriter, r *http.Request, service *logs.Service, host string) {
	var args followArgs
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
	if err != nil || !decodeFrame(body, &args, "kind", "target", "asRoot") ||
		len(args.Target) > 4096 || strings.ContainsAny(args.Target, "\x00\r\n") {
		writeJSON(w, http.StatusBadRequest, apperr.New(apperr.InvalidInput, "invalid log source"))
		return
	}
	response := http.NewResponseController(w)
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.WriteHeader(http.StatusOK)
	send := func(value any) error {
		if err := response.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
			return err
		}
		if err := json.NewEncoder(w).Encode(value); err != nil {
			return err
		}
		if err := response.Flush(); err != nil {
			return err
		}
		return response.SetWriteDeadline(time.Time{})
	}
	if err := response.Flush(); err != nil {
		return
	}
	if err := response.SetWriteDeadline(time.Time{}); err != nil {
		return
	}
	err = service.Follow(r.Context(), host, logs.Source{Kind: args.Kind, Target: args.Target}, args.AsRoot, func(line string) error {
		return send(struct {
			Line string `json:"line"`
		}{line})
	})
	if r.Context().Err() != nil {
		return
	}
	end := struct {
		End   bool `json:"end"`
		Error any  `json:"error,omitempty"`
	}{End: true}
	if err != nil {
		end.Error = apperr.Format(bindingError(err))
	}
	_ = send(end)
}
