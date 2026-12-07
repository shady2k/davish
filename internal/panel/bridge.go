package panel

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"time"

	"davish/internal/apperr"
	"davish/internal/svc"
)

const (
	bridgeVersion = 1
	bridgeList    = "services.list"
	maxFrame      = 2 << 20
)

type bridge struct {
	ctx    context.Context
	cancel context.CancelFunc
	wire   net.Conn
	frames chan []byte
	slot   chan struct{}
}

// ServeBridge attaches to the launcher's authenticated socket. That
// connection is the panel's lifetime and carries only typed Services data.
func ServeBridge(ctx context.Context, host, module, socket, token string, assets fs.FS, ready func(string) error) error {
	p, err := newPanel(host, module, nil)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	b, err := openBridge(ctx, cancel, socket, token)
	if err != nil {
		return err
	}
	p.list = b.list
	return p.Serve(ctx, assets, ready)
}

func openBridge(ctx context.Context, cancel context.CancelFunc, socket, token string) (*bridge, error) {
	if !validSocket(socket) {
		return nil, errors.New("panel requires a private Unix socket")
	}
	if len(token) != 64 {
		return nil, errors.New("panel requires a launch token")
	}
	if _, err := hex.DecodeString(token); err != nil {
		return nil, errors.New("invalid panel launch token")
	}
	wire, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", socket)
	if err != nil {
		return nil, errors.New("could not connect to the panel bridge")
	}
	context.AfterFunc(ctx, func() { _ = wire.Close() })
	b := &bridge{ctx: ctx, cancel: cancel, wire: wire, frames: make(chan []byte, 1), slot: make(chan struct{}, 1)}
	scan := bufio.NewScanner(wire)
	scan.Buffer(make([]byte, 4096), maxFrame)
	if err := b.authenticate(scan, token); err != nil {
		return nil, err
	}
	go b.receive(scan)
	return b, nil
}

func validSocket(socket string) bool {
	if !filepath.IsAbs(socket) || filepath.Clean(socket) != socket {
		return false
	}
	parent, err := os.Lstat(filepath.Dir(socket))
	if err != nil || !parent.IsDir() || parent.Mode().Perm() != 0o700 {
		return false
	}
	info, err := os.Lstat(socket)
	return err == nil && info.Mode()&os.ModeSocket != 0 && info.Mode().Perm() == 0o600
}

func (b *bridge) authenticate(scan *bufio.Scanner, token string) error {
	hello := struct {
		Op      string `json:"op"`
		Version int    `json:"version"`
		Token   string `json:"token"`
	}{"hello", bridgeVersion, token}
	var reply struct {
		Op      string `json:"op"`
		Version int    `json:"version"`
	}
	if b.wire.SetDeadline(time.Now().Add(5*time.Second)) != nil ||
		json.NewEncoder(b.wire).Encode(hello) != nil || !scan.Scan() ||
		!decodeFrame(scan.Bytes(), &reply, "op", "version") || reply.Op != hello.Op || reply.Version != bridgeVersion ||
		b.wire.SetDeadline(time.Time{}) != nil {
		return errors.New("panel bridge authentication failed")
	}
	return nil
}

func (b *bridge) receive(scan *bufio.Scanner) {
	defer b.cancel()
	for scan.Scan() {
		select {
		case b.frames <- bytes.Clone(scan.Bytes()):
		case <-b.ctx.Done():
			return
		default:
			return
		}
	}
}

// Check exact wire keys before decoding values. encoding/json otherwise
// accepts case-insensitive field names that the bridge schema does not.
func decodeFrame(frame []byte, dst any, keys ...string) bool {
	var object map[string]json.RawMessage
	if json.Unmarshal(frame, &object) != nil || len(object) != len(keys) {
		return false
	}
	for _, key := range keys {
		if _, ok := object[key]; !ok {
			return false
		}
	}
	return json.Unmarshal(frame, dst) == nil
}

func bridgeOffline() error {
	return apperr.New(apperr.ConnNotConnected, "panel bridge is closed")
}

func (b *bridge) list(ctx context.Context) ([]svc.Unit, error) {
	select {
	case b.slot <- struct{}{}:
		defer func() { <-b.slot }()
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-b.ctx.Done():
		return nil, bridgeOffline()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if b.ctx.Err() != nil {
		return nil, bridgeOffline()
	}
	// Only one response can be in flight. If it is abandoned, close the
	// socket so that a late response cannot land in the next request.
	stop := context.AfterFunc(ctx, b.cancel)
	defer stop()
	request := struct {
		Op string `json:"op"`
	}{bridgeList}
	if err := json.NewEncoder(b.wire).Encode(request); err != nil {
		b.cancel()
		return nil, bridgeOffline()
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-b.ctx.Done():
		return nil, bridgeOffline()
	case frame := <-b.frames:
		return b.listResult(frame)
	}
}

func (b *bridge) listResult(frame []byte) ([]svc.Unit, error) {
	var reply struct {
		Op     string            `json:"op"`
		Status string            `json:"status"`
		Units  []json.RawMessage `json:"units"`
	}
	if decodeFrame(frame, &reply, "op", "status", "units") && reply.Op == bridgeList && reply.Units != nil {
		switch {
		case reply.Status == "tool_missing" && len(reply.Units) == 0:
			return nil, apperr.New(apperr.CmdMissing, "systemctl is not available")
		case reply.Status == "unavailable" && len(reply.Units) == 0:
			return nil, apperr.New(apperr.ConnNotConnected, "service data is unavailable")
		case reply.Status == "ok":
			if units, ok := decodeUnits(reply.Units); ok {
				return units, nil
			}
		}
	}
	b.cancel()
	return nil, apperr.New(apperr.Internal, "invalid services reply from the panel bridge")
}

func decodeUnits(rows []json.RawMessage) ([]svc.Unit, bool) {
	units := make([]svc.Unit, 0, len(rows))
	for _, row := range rows {
		var u struct {
			Name        *string `json:"name"`
			Load        *string `json:"load"`
			Active      *string `json:"active"`
			Sub         *string `json:"sub"`
			Description *string `json:"description"`
		}
		if !decodeFrame(row, &u, "name", "load", "active", "sub", "description") ||
			u.Name == nil || *u.Name == "" || u.Load == nil ||
			u.Active == nil || u.Sub == nil || u.Description == nil {
			return nil, false
		}
		units = append(units, svc.Unit{Name: *u.Name, Load: *u.Load, Active: *u.Active, Sub: *u.Sub, Description: *u.Description})
	}
	return units, true
}
