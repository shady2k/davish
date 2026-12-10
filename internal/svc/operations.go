package svc

import (
	"context"

	"davish/internal/audit"
	"davish/internal/conn"
	"davish/internal/shellx"
)

// NewWithTransport uses the launcher-bound transport for the stock service.
func NewWithTransport(source conn.TransportSource) *Service {
	return &Service{transport: source}
}

func (s *Service) exec(ctx context.Context, serverID string, action conn.ExecAction) (audit.Result, error) {
	if t := s.transport.Transport(serverID); t != nil {
		return t.Exec(ctx, conn.ExecRequest{Action: action})
	}
	return audit.Result{}, conn.ErrUnsupported
}

func (s *Service) readStatus(ctx context.Context, serverID, unit string, args []string) (audit.Result, error) {
	if s.transport != nil {
		return s.exec(ctx, serverID, conn.SystemdStatus{Unit: unit})
	}
	return s.run.Run(ctx, serverID, app, shellx.Cmd("systemctl", args...))
}

func (s *Service) readUptime(ctx context.Context, serverID string) (audit.Result, error) {
	if s.transport != nil {
		return s.exec(ctx, serverID, conn.SystemdUptime{})
	}
	return s.run.Run(ctx, serverID, app, shellx.Cmd("cat", "/proc/uptime"))
}

func (s *Service) readJournal(ctx context.Context, serverID, unit string, cmd shellx.Command) (audit.Result, error) {
	if s.transport != nil {
		return s.exec(ctx, serverID, conn.SystemdJournal{Unit: unit})
	}
	return s.run.Run(ctx, serverID, app, cmd)
}
