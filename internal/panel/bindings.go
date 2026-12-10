package panel

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"davish/internal/apperr"
	"davish/internal/conn"
)

type binding struct {
	arity int
	call  func(context.Context, []json.RawMessage) (any, error)
}

func (p *panel) callBinding(w http.ResponseWriter, r *http.Request, name string) {
	if stream := p.streams[name]; stream != nil {
		stream(w, r)
		return
	}
	binding, ok := p.bindings[name]
	if !ok {
		http.NotFound(w, r)
		return
	}
	var raw []json.RawMessage
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxFrame))
	if d.Decode(&raw) != nil || raw == nil || len(raw) != binding.arity || d.Decode(new(any)) != io.EOF {
		writeJSON(w, http.StatusBadRequest, apperr.New(apperr.InvalidInput, "invalid panel binding arguments"))
		return
	}
	// A host operation may wait for approval. Apply the HTTP write
	// deadline only once the operation has produced a response.
	response := http.NewResponseController(w)
	_ = response.SetWriteDeadline(time.Time{})
	value, err := binding.call(r.Context(), raw)
	_ = response.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if err != nil {
		failure := bindingError(err)
		var appError *apperr.Error
		status := http.StatusBadGateway
		if errors.As(failure, &appError) && appError.Code == apperr.InvalidInput {
			status = http.StatusBadRequest
		}
		writeJSON(w, status, apperr.Format(failure))
		return
	}
	writeJSON(w, http.StatusOK, value)
}

func bindingError(err error) error {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return apperr.New(apperr.CmdTimeout, "panel operation timed out")
	case errors.Is(err, context.Canceled):
		return apperr.New(apperr.CmdFailed, "panel operation was cancelled")
	case errors.Is(err, conn.ErrUnsupported):
		return apperr.New(apperr.PlatformUnsupported, "operation unavailable in the panel")
	case errors.Is(err, conn.ErrTruncated):
		return apperr.New(apperr.CmdFailed, "panel output exceeded the limit")
	default:
		return err
	}
}
