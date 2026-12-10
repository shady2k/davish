package panel

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"davish/internal/apperr"
	"davish/internal/logs"
)

type followArgs struct {
	Kind   string `json:"kind"`
	Target string `json:"target"`
	AsRoot bool   `json:"asRoot"`
}

func (b *bridge) followLogs(w http.ResponseWriter, r *http.Request) {
	var args followArgs
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
	if err != nil || !decodeFrame(body, &args, "kind", "target", "asRoot") ||
		len(args.Target) > 4096 || strings.ContainsAny(args.Target, "\x00\r\n") {
		writeJSON(w, http.StatusBadRequest, apperr.New(apperr.InvalidInput, "invalid log source"))
		return
	}
	if _, err := logs.Command(logs.Source{Kind: args.Kind, Target: args.Target}); err != nil {
		writeJSON(w, http.StatusBadRequest, apperr.Format(err))
		return
	}
	source, err := b.openStream("logs.follow", args)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, apperr.Format(err))
		return
	}
	defer b.cancelStream(source)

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
	if err := send(struct{}{}); err != nil {
		return
	}
	rdr := &streamReader{ctx: r.Context(), done: b.done, s: source}
	var sendErr error
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	rdr.ctx = ctx
	err = logs.ReadLines(rdr, func(line string) {
		if sendErr == nil {
			sendErr = send(struct {
				Line string `json:"line"`
			}{line})
			if sendErr != nil {
				cancel()
			}
		}
	})
	if sendErr != nil || r.Context().Err() != nil {
		return
	}
	end := struct {
		End   bool `json:"end"`
		Error any  `json:"error,omitempty"`
	}{End: true}
	if err != nil && !errors.Is(err, io.EOF) {
		end.Error = apperr.Format(bindingError(err))
	}
	_ = send(end)
}
