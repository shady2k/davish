package svc

import (
	"context"

	"davish/internal/audit"
	"davish/internal/shellx"
)

// Operations is the systemd capability of a host-bound transport. The
// receiver revalidates each operation and owns approval and elevation.
type Operations interface {
	ListUnits(context.Context, UnitFormat) (audit.Result, error)
	UnitStatus(ctx context.Context, unit string) (audit.Result, error)
	Uptime(context.Context) (audit.Result, error)
	UnitJournal(ctx context.Context, unit string) (audit.Result, error)
	ActOnUnit(ctx context.Context, unit, action string) (audit.Result, error)
	RemoveUnit(ctx context.Context, plan RemovePlan) (audit.Result, error)
}

// NewWithOperations wires the normal service to named host operations.
func NewWithOperations(operations Operations) *Service {
	return &Service{operations: operations}
}

func (s *Service) readStatus(ctx context.Context, serverID, unit string, args []string) (audit.Result, error) {
	if s.operations != nil {
		return s.operations.UnitStatus(ctx, unit)
	}
	return s.run.Run(ctx, serverID, app, shellx.Cmd("systemctl", args...))
}

func (s *Service) readUptime(ctx context.Context, serverID string) (audit.Result, error) {
	if s.operations != nil {
		return s.operations.Uptime(ctx)
	}
	return s.run.Run(ctx, serverID, app, shellx.Cmd("cat", "/proc/uptime"))
}

func (s *Service) readJournal(ctx context.Context, serverID, unit string, cmd shellx.Command) (audit.Result, error) {
	if s.operations != nil {
		return s.operations.UnitJournal(ctx, unit)
	}
	return s.run.Run(ctx, serverID, app, cmd)
}
