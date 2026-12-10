package panel

import (
	"context"

	"davish/internal/conn"
	"davish/internal/svc"
)

func (b *bridge) Exec(ctx context.Context, req conn.ExecRequest) (conn.ExecResult, error) {
	if len(req.Argv) != 0 || req.Line != "" || len(req.Stdin) != 0 {
		return conn.ExecResult{}, conn.ErrUnsupported
	}
	action, unit := "", ""
	switch args := req.Action.(type) {
	case conn.SystemdListUnits:
		if args.Format != string(svc.UnitsJSON) && args.Format != string(svc.UnitsPlain) {
			return conn.ExecResult{}, conn.ErrUnsupported
		}
		action = "systemd.list-units"
	case conn.SystemdStatus:
		action, unit = "systemd.status", args.Unit
	case conn.SystemdUptime:
		action = "systemd.uptime"
	case conn.SystemdJournal:
		action, unit = "systemd.journal", args.Unit
	case conn.SystemdAct:
		if _, err := svc.PlanAction(args.Unit, args.Action); err != nil {
			return conn.ExecResult{}, err
		}
		action, unit = systemdAct, args.Unit
	case conn.SystemdRemove:
		action, unit = systemdRemove, args.Unit
	default:
		return conn.ExecResult{}, conn.ErrUnsupported
	}
	if action != "systemd.list-units" && action != "systemd.uptime" {
		if err := svc.CheckUnit(unit); err != nil {
			return conn.ExecResult{}, err
		}
	}
	return b.exec(ctx, action, req.Action)
}

// File operations are unavailable on this transport until the launcher provides them.
func (*bridge) SFTP() conn.FileOps { return nil }
