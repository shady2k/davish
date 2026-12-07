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
	"davish/internal/runner"
	"davish/internal/svc"
)

const (
	bridgeVersion = 2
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
func ServeBridge(ctx context.Context, host, module, origin, socket, token string, assets fs.FS, ready func(string) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	b := &bridge{ctx: ctx, cancel: cancel, frames: make(chan []byte, 1), slot: make(chan struct{}, 1)}
	p, err := New(host, module, origin, b.readUnits)
	if err != nil {
		return err
	}
	if err := b.open(socket, token); err != nil {
		return err
	}
	return p.Serve(ctx, assets, ready)
}

func (b *bridge) open(socket, token string) error {
	if !validSocket(socket) {
		return errors.New("panel requires a private Unix socket")
	}
	if len(token) != 64 {
		return errors.New("panel requires a launch token")
	}
	if _, err := hex.DecodeString(token); err != nil {
		return errors.New("invalid panel launch token")
	}
	wire, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(b.ctx, "unix", socket)
	if err != nil {
		return errors.New("could not connect to the panel bridge")
	}
	context.AfterFunc(b.ctx, func() { _ = wire.Close() })
	b.wire = wire
	scan := bufio.NewScanner(wire)
	scan.Buffer(make([]byte, 4096), maxFrame)
	if err := b.authenticate(scan, token); err != nil {
		return err
	}
	go b.receive(scan)
	return nil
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

func (b *bridge) readUnits(ctx context.Context, format svc.UnitFormat) (runner.Result, error) {
	select {
	case b.slot <- struct{}{}:
		defer func() { <-b.slot }()
	case <-ctx.Done():
		return runner.Result{}, ctx.Err()
	case <-b.ctx.Done():
		return runner.Result{}, bridgeOffline()
	}
	if err := ctx.Err(); err != nil {
		return runner.Result{}, err
	}
	if b.ctx.Err() != nil {
		return runner.Result{}, bridgeOffline()
	}
	// Only one response can be in flight. If it is abandoned, close the
	// socket so that a late response cannot land in the next request.
	stop := context.AfterFunc(ctx, b.cancel)
	defer stop()
	request := struct {
		Op     string         `json:"op"`
		Format svc.UnitFormat `json:"format"`
	}{bridgeList, format}
	if err := json.NewEncoder(b.wire).Encode(request); err != nil {
		b.cancel()
		return runner.Result{}, bridgeOffline()
	}
	select {
	case <-ctx.Done():
		return runner.Result{}, ctx.Err()
	case <-b.ctx.Done():
		return runner.Result{}, bridgeOffline()
	case frame := <-b.frames:
		return b.listResult(frame)
	}
}

func (b *bridge) listResult(frame []byte) (runner.Result, error) {
	var reply struct {
		Op     string  `json:"op"`
		Status string  `json:"status"`
		Exit   *int    `json:"exit"`
		Stdout *string `json:"stdout"`
	}
	if decodeFrame(frame, &reply, "op", "status", "exit", "stdout") && reply.Op == bridgeList &&
		reply.Exit != nil && reply.Stdout != nil {
		switch {
		case reply.Status == "ok" && *reply.Exit >= 0 && *reply.Exit <= 255:
			return runner.Result{Exit: *reply.Exit, Stdout: []byte(*reply.Stdout)}, nil
		case reply.Status == "unavailable" && *reply.Exit == 0 && *reply.Stdout == "":
			return runner.Result{}, apperr.New(apperr.ConnNotConnected, "service data is unavailable")
		}
	}
	b.cancel()
	return runner.Result{}, apperr.New(apperr.Internal, "invalid services reply from the panel bridge")
}
