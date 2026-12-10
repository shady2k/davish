// Package panel serves a single module for a host selected by its launcher.
package panel

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"davish/internal/svc"
)

const (
	services  = "services"
	logModule = "logs"
)

// An origin must be a single CSP host source with a concrete scheme and host.
var originPattern = regexp.MustCompile(`^[a-z][a-z0-9+.-]*://[a-z0-9-]+(\.[a-z0-9-]+)*(:([1-9][0-9]{0,4}))?$`)

type panel struct {
	host, module, origin, theme string
	unavailable                 string
	bindings                    map[string]binding
	streams                     map[string]http.HandlerFunc
}

// Each factory mounts only the selected applet's binding surface.
var modules = map[string]func(*panel, *bridge){
	"monitor": mountMonitor,
	"deploy":  mountDeploy,
	"ollama": func(p *panel, _ *bridge) {
		p.unavailable = "ollama-dial"
	},
	services: func(p *panel, b *bridge) {
		p.bindings = serviceBindings(svc.NewWithOperations(b), p.host)
	},
	logModule: func(p *panel, b *bridge) {
		p.streams = map[string]http.HandlerFunc{"LogsFollow": b.followLogs}
	},
}

// Serve authenticates before announcing the one-use bootstrap URL. The
// launcher owns the socket, the chosen host connection and its audit log.
func Serve(ctx context.Context, host, module, origin, theme, socket, token string, assets fs.FS, ready func(string) error) error {
	if strings.TrimSpace(host) == "" {
		return errors.New("panel requires a host label")
	}
	mount, available := modules[module]
	if !available {
		return errors.New("module unavailable in the panel")
	}
	if !validOrigin(origin) {
		return errors.New("panel requires one concrete embedding origin")
	}
	if theme != "" && theme != "light" && theme != "dark" {
		return errors.New("panel theme must be light or dark")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	b, err := openBridge(ctx, cancel, socket, token)
	if err != nil {
		return err
	}
	p := panel{host: host, module: module, origin: origin, theme: theme}
	mount(&p, b)
	return p.serve(ctx, assets, ready)
}

func validOrigin(origin string) bool {
	match := originPattern.FindStringSubmatch(origin)
	if match == nil {
		return false
	}
	if match[3] == "" {
		return true
	}
	_, err := strconv.ParseUint(match[3], 10, 16)
	return err == nil
}
