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
	"davish/internal/svc"
)

const panelBindingTimeout = 30 * time.Second

type binding struct {
	arity int
	call  func(context.Context, []json.RawMessage) (any, error)
}

func stringBinding(arity int, call func(context.Context, []string) (any, error)) binding {
	return binding{arity, func(ctx context.Context, raw []json.RawMessage) (any, error) {
		args := make([]string, len(raw))
		for i, value := range raw {
			var arg *string
			if json.Unmarshal(value, &arg) != nil || arg == nil {
				return nil, apperr.New(apperr.InvalidInput, "invalid panel binding arguments")
			}
			args[i] = *arg
		}
		return call(ctx, args)
	}}
}

func serviceBindings(service *svc.Service, host string) map[string]binding {
	return map[string]binding{
		"ServicesList": stringBinding(0, func(ctx context.Context, _ []string) (any, error) {
			units, err := service.List(ctx, host)
			if units == nil && err == nil {
				units = []svc.Unit{}
			}
			return units, err
		}),
		"ServicesStatus": stringBinding(1, func(ctx context.Context, args []string) (any, error) {
			return service.Status(ctx, host, args[0])
		}),
		"ServicesJournal": stringBinding(1, func(ctx context.Context, args []string) (any, error) {
			return service.Journal(ctx, host, args[0])
		}),
		"ServicesPlan": stringBinding(2, func(_ context.Context, args []string) (any, error) {
			return svc.PlanAction(args[0], args[1])
		}),
		"ServicesAct": stringBinding(2, func(ctx context.Context, args []string) (any, error) {
			return nil, service.Act(ctx, host, args[0], args[1])
		}),
		"ServicesPlanRemove": stringBinding(1, func(ctx context.Context, args []string) (any, error) {
			return service.PlanRemove(ctx, host, args[0])
		}),
		"ServicesRemove": stringBinding(2, func(ctx context.Context, args []string) (any, error) {
			return nil, service.Remove(ctx, host, args[0], args[1])
		}),
	}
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
	limit := int64(16 << 10)
	if name == "FilesSave" {
		limit += 4 * (panelEditLimit + 2) / 3
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	if d.Decode(&raw) != nil || raw == nil || len(raw) != binding.arity || d.Decode(new(any)) != io.EOF {
		writeJSON(w, http.StatusBadRequest, apperr.New(apperr.InvalidInput, "invalid panel binding arguments"))
		return
	}
	ctx := r.Context()
	switch name {
	case "ServicesAct", "ServicesRemove", "FilesSave", "FilesCreate", "FilesMkdir", "FilesRename":
		// Approval runs on the launcher. Keep the HTTP request alive
		// until its authoritative reply or the frame is closed.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	default:
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, panelBindingTimeout)
		defer cancel()
	}
	value, err := binding.call(ctx, raw)
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(5 * time.Second))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, apperr.Format(bindingError(err)))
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
