package panel

import (
	"context"

	"davish/internal/conn"
	"davish/internal/svc"
)

type unitArgs struct {
	Unit string `json:"unit"`
}

func (b *bridge) ListUnits(ctx context.Context, format svc.UnitFormat) (conn.ExecResult, error) {
	if format != svc.UnitsJSON && format != svc.UnitsPlain {
		return conn.ExecResult{}, conn.ErrUnsupported
	}
	return b.exec(ctx, "systemd.list-units", struct {
		Format svc.UnitFormat `json:"format"`
	}{format})
}

func (b *bridge) UnitStatus(ctx context.Context, unit string) (conn.ExecResult, error) {
	return b.forUnit(ctx, "systemd.status", unit)
}

func (b *bridge) Uptime(ctx context.Context) (conn.ExecResult, error) {
	return b.exec(ctx, "systemd.uptime", struct{}{})
}

func (b *bridge) UnitJournal(ctx context.Context, unit string) (conn.ExecResult, error) {
	return b.forUnit(ctx, "systemd.journal", unit)
}

func (b *bridge) ActOnUnit(ctx context.Context, unit, action string) (conn.ExecResult, error) {
	if _, err := svc.PlanAction(unit, action); err != nil {
		return conn.ExecResult{}, err
	}
	return b.exec(ctx, "systemd.act", struct {
		unitArgs
		Action string `json:"action"`
	}{unitArgs{unit}, action})
}

func (b *bridge) RemoveUnit(ctx context.Context, plan svc.RemovePlan) (conn.ExecResult, error) {
	if err := svc.CheckUnit(plan.Unit); err != nil {
		return conn.ExecResult{}, err
	}
	// The runner compares these preconditions with its own plan before
	// removal. The display command and the sudo variant stay in the applet.
	return b.exec(ctx, "systemd.remove", struct {
		unitArgs
		Mode     string   `json:"mode"`
		File     string   `json:"file"`
		Triggers []string `json:"triggers"`
	}{unitArgs{plan.Unit}, plan.Mode, plan.File, append([]string{}, plan.Triggers...)})
}

func (b *bridge) forUnit(ctx context.Context, action, unit string) (conn.ExecResult, error) {
	if err := svc.CheckUnit(unit); err != nil {
		return conn.ExecResult{}, err
	}
	return b.exec(ctx, action, unitArgs{unit})
}
