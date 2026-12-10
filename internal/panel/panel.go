// Package panel serves a single module for a host selected by its launcher.
package panel

import (
	"context"
	"errors"
	"io/fs"
	"regexp"
	"strconv"
	"strings"

	"davish/internal/audit"
	"davish/internal/svc"
)

const services = "services"

// An origin must be a single CSP host source with a concrete scheme and host.
var originPattern = regexp.MustCompile(`^[a-z][a-z0-9+.-]*://[a-z0-9-]+(\.[a-z0-9-]+)*(:([1-9][0-9]{0,4}))?$`)

type panel struct {
	host, module, origin, theme string
	services             *svc.Service
}

// Serve authenticates before announcing the one-use bootstrap URL. The
// launcher owns the socket, the chosen host connection and its audit log.
func Serve(ctx context.Context, host, module, origin, theme, socket, token string, assets fs.FS, ready func(string) error) error {
	if strings.TrimSpace(host) == "" {
		return errors.New("panel requires a host label")
	}
	// The only installed capability is the read-only services list.
	if module != services {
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
	p := panel{host: host, module: module, origin: origin, theme: theme, services: svc.New(audit.NewRunner(b, nil))}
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
