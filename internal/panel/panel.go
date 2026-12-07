// Package panel serves a single module for a host selected at launch.
package panel

import (
	"errors"
	"regexp"
	"strconv"
	"strings"

	"davish/internal/svc"
)

const services = "services"

// An origin must be a single CSP host source with a concrete scheme and host.
var originPattern = regexp.MustCompile(`^[a-z][a-z0-9+.-]*://[a-z0-9-]+(\.[a-z0-9-]+)*(:([1-9][0-9]{0,4}))?$`)

// Panel owns the fixed host, trusted embedding origin and sole data operation.
type Panel struct {
	host   string
	origin string
	read   svc.ReadUnits
}

// New prepares a panel with a fixed launch policy and service source.
func New(host, module, origin string, read svc.ReadUnits) (*Panel, error) {
	if strings.TrimSpace(host) == "" {
		return nil, errors.New("panel requires a host")
	}
	if module != services {
		return nil, errors.New("panel supports only the services module")
	}
	if !validOrigin(origin) {
		return nil, errors.New("panel requires one concrete embedding origin")
	}
	if read == nil {
		return nil, errors.New("panel requires a services source")
	}
	return &Panel{host: host, origin: origin, read: read}, nil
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
