package panel

import (
	"bytes"
	"context"
	"encoding/json"

	"davish/internal/apperr"
	"davish/internal/conn"
	"davish/internal/deploy"
)

func mountDeploy(p *panel, _ conn.TransportSource) {
	p.bindings = map[string]binding{
		"DeployPlan": {1, func(_ context.Context, args []json.RawMessage) (any, error) {
			d := json.NewDecoder(bytes.NewReader(args[0]))
			d.DisallowUnknownFields()
			var spec *deploy.Spec
			if d.Decode(&spec) != nil || spec == nil {
				return nil, apperr.New(apperr.InvalidInput, "invalid deploy plan")
			}
			return deploy.Make(*spec)
		}},
	}
}
