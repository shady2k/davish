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

	"davish/internal/conn"
	"davish/internal/svc"
)

const (
	panelHostID = "panel"
	services    = "services"
	logModule   = "logs"
)

// An origin must be a single CSP host source with a concrete scheme and host.
var originPattern = regexp.MustCompile(`^[a-z][a-z0-9+.-]*://[a-z0-9-]+(\.[a-z0-9-]+)*(:([1-9][0-9]{0,4}))?$`)

type panel struct {
	host, module, origin, theme string
	unavailable                 string
	local                       bool
	bindings                    map[string]binding
	streams                     map[string]http.HandlerFunc
}

// Each factory mounts only the selected applet's binding surface.
var modules = map[string]func(*panel, conn.TransportSource){
	"monitor":  mountMonitor,
	"files":    mountFiles,
	"deploy":   mountDeploy,
	"snippets": func(*panel, conn.TransportSource) {}, // Renderer-only.
	"ollama": func(p *panel, _ conn.TransportSource) {
		p.unavailable = "ollama-dial"
	},
	services: func(p *panel, source conn.TransportSource) {
		p.bindings = serviceBindings(svc.NewWithTransport(source), panelHostID)
	},
	logModule: mountLogs,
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
	p := panel{host: host, module: module, origin: origin, theme: theme, local: b.local}
	mount(&p, b.transportSource())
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
