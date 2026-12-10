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
	action := ""
	switch args := req.Action.(type) {
	case conn.SystemdListUnits:
		if args.Format != string(svc.UnitsJSON) && args.Format != string(svc.UnitsPlain) {
			return conn.ExecResult{}, conn.ErrUnsupported
		}
		action = "systemd.list-units"
	case conn.SystemdStatus:
		if err := svc.CheckUnit(args.Unit); err != nil {
			return conn.ExecResult{}, err
		}
		action = "systemd.status"
	case conn.SystemdUptime:
		action = "systemd.uptime"
	case conn.SystemdJournal:
		if err := svc.CheckUnit(args.Unit); err != nil {
			return conn.ExecResult{}, err
		}
		action = "systemd.journal"
	case conn.SystemdAct:
		if _, err := svc.PlanAction(args.Unit, args.Action); err != nil {
			return conn.ExecResult{}, err
		}
		action = systemdAct
	case conn.SystemdRemove:
		if err := svc.CheckUnit(args.Unit); err != nil {
			return conn.ExecResult{}, err
		}
		action = systemdRemove
	case conn.LogsSearch:
		action = "logs.search"
	case conn.LogsAround:
		action = "logs.around"
	case conn.MonitorReport:
		switch args {
		case conn.MonitorInfo, conn.MonitorProcesses, conn.MonitorGPUProcesses:
			return b.exec(ctx, string(args), struct{}{})
		default:
			return conn.ExecResult{}, conn.ErrUnsupported
		}
	default:
		return conn.ExecResult{}, conn.ErrUnsupported
	}
	return b.exec(ctx, action, req.Action)
}
