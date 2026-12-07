// Package panel serves a single module for a host selected at launch.
package panel

import (
	"context"
	"errors"
	"strings"

	"davish/internal/runner"
	"davish/internal/svc"
)

const services = "services"

type listServices func(context.Context) ([]svc.Unit, error)

// Panel owns the fixed host and its sole data operation.
type Panel struct {
	host string
	list listServices
}

// New uses an injected command runner for a fixed host and module.
func New(host, module string, source runner.CommandRunner) (*Panel, error) {
	if source == nil {
		return nil, errors.New("panel requires a command source")
	}
	return newPanel(host, module, func(ctx context.Context) ([]svc.Unit, error) {
		return svc.List(ctx, source, host)
	})
}

func newPanel(host, module string, list listServices) (*Panel, error) {
	if strings.TrimSpace(host) == "" {
		return nil, errors.New("panel requires a host")
	}
	if module != services {
		return nil, errors.New("panel supports only the services module")
	}
	return &Panel{host: host, list: list}, nil
}
