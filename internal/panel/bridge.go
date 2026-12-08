package panel

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"time"
	"unicode/utf8"

	"davish/internal/apperr"
	"davish/internal/conn"
	"davish/internal/svc"
)

const (
	bridgeVersion = "davish-panel-v3"
	listUnitsOp   = "systemd.list-units"
	maxFrame      = 2 << 20
	// Keep draining briefly after an HTTP timeout. The protocol has no
	// request ID, so the socket cannot carry another request if this expires.
	listReplyTimeout = serviceListTimeout + 5*time.Second
)

type bridge struct {
	ctx    context.Context
	cancel context.CancelFunc
	wire   net.Conn
	frames chan []byte
	done   chan struct{}
	slot   chan struct{}
}

func openBridge(ctx context.Context, cancel context.CancelFunc, socket, token string) (*bridge, error) {
	if !validSocket(socket) {
		return nil, errors.New("panel requires a private Unix socket")
	}
	if decoded, err := hex.DecodeString(token); err != nil || len(decoded) != 32 {
		return nil, errors.New("panel requires a launch token")
	}
	wire, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", socket)
	if err != nil {
		return nil, errors.New("could not connect to the panel bridge")
	}
	b := &bridge{
		ctx: ctx, cancel: cancel, wire: wire, frames: make(chan []byte, 1),
		done: make(chan struct{}), slot: make(chan struct{}, 1),
	}
	context.AfterFunc(ctx, func() { _ = wire.Close() })
	scan := bufio.NewScanner(wire)
	scan.Buffer(make([]byte, 4096), maxFrame)
	scan.Split(frameLine)
	if err := b.authenticate(scan, token); err != nil {
		cancel()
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

func frameLine(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF && len(data) != 0 {
		return 0, nil, io.ErrUnexpectedEOF
	}
	return 0, nil, nil
}

func (b *bridge) authenticate(scan *bufio.Scanner, token string) error {
	hello := struct {
		Op      string `json:"op"`
		Version string `json:"version"`
		Token   string `json:"token"`
	}{"hello", bridgeVersion, token}
	var reply struct {
		Op      string `json:"op"`
		Version string `json:"version"`
	}
	if b.wire.SetDeadline(time.Now().Add(5*time.Second)) != nil ||
		json.NewEncoder(b.wire).Encode(hello) != nil || !scan.Scan() ||
		!decodeFrame(scan.Bytes(), &reply, "op", "version") || reply.Op != hello.Op || reply.Version != bridgeVersion ||
		b.wire.SetDeadline(time.Time{}) != nil {
		return errors.New("panel bridge handshake requires " + bridgeVersion)
	}
	return nil
}

func (b *bridge) receive(scan *bufio.Scanner) {
	defer close(b.done)
	defer b.wire.Close() //nolint:errcheck // no more exchanges
	for scan.Scan() {
		select {
		case b.frames <- bytes.Clone(scan.Bytes()):
		case <-b.ctx.Done():
			return
		default:
			b.cancel()
			return
		}
	}
	// When our exchange deadline retires the socket, keep HTTP available
	// so the frame can display the connection error. Peer closure still
	// ends the panel.
	if !errors.Is(scan.Err(), os.ErrDeadlineExceeded) {
		b.cancel()
	}
}

// decodeFrame rejects unknown, missing, null, and duplicate fields. The
// standard decoder alone also accepts case-insensitive field names.
func decodeFrame(frame []byte, dst any, keys ...string) bool {
	if !utf8.Valid(frame) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(frame))
	start, err := d.Token()
	if err != nil || start != json.Delim('{') {
		return false
	}
	seen := make(map[string]bool, len(keys))
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		if err != nil || !ok || seen[key] || !slices.Contains(keys, key) {
			return false
		}
		seen[key] = true
		var raw json.RawMessage
		if d.Decode(&raw) != nil || bytes.Equal(raw, []byte("null")) {
			return false
		}
	}
	return len(seen) == len(keys) && json.Unmarshal(frame, dst) == nil
}

func bridgeOffline() error {
	return apperr.New(apperr.ConnNotConnected, "panel connection lost")
}

func (b *bridge) Transport(string) conn.Transport { return b }

func (b *bridge) SFTP() conn.FileOps { return nil }

func (b *bridge) Exec(ctx context.Context, req conn.ExecRequest) (conn.ExecResult, error) {
	if req.Line != "" || req.Stdin != nil {
		return conn.ExecResult{}, conn.ErrUnsupported
	}
	for _, format := range []svc.UnitFormat{svc.UnitsJSON, svc.UnitsPlain} {
		if slices.Equal(req.Argv, svc.ListCommand(format).Args()) {
			return b.listUnits(ctx, format)
		}
	}
	return conn.ExecResult{}, conn.ErrUnsupported
}

func (b *bridge) listUnits(ctx context.Context, format svc.UnitFormat) (conn.ExecResult, error) {
	select {
	case b.slot <- struct{}{}:
	case <-ctx.Done():
		return conn.ExecResult{}, ctx.Err()
	case <-b.ctx.Done():
		return conn.ExecResult{}, bridgeOffline()
	case <-b.done:
		return conn.ExecResult{}, bridgeOffline()
	}
	if err := ctx.Err(); err != nil {
		<-b.slot
		return conn.ExecResult{}, err
	}
	type reply struct {
		result conn.ExecResult
		err    error
	}
	result := make(chan reply, 1)
	// Keep the slot until the reply has been consumed, even when its HTTP
	// request has ended. The next caller cannot see the late frame.
	go func() {
		defer func() { <-b.slot }()
		res, err := b.exchangeList(format)
		result <- reply{res, err}
	}()
	select {
	case <-ctx.Done():
		return conn.ExecResult{}, ctx.Err()
	case r := <-result:
		if err := ctx.Err(); err != nil {
			return conn.ExecResult{}, err
		}
		return r.result, r.err
	}
}

func (b *bridge) exchangeList(format svc.UnitFormat) (conn.ExecResult, error) {
	select {
	case <-b.ctx.Done():
		return conn.ExecResult{}, bridgeOffline()
	case <-b.done:
		return conn.ExecResult{}, bridgeOffline()
	default:
	}
	if err := b.wire.SetDeadline(time.Now().Add(listReplyTimeout)); err != nil {
		b.cancel()
		return conn.ExecResult{}, bridgeOffline()
	}
	request := struct {
		Op     string         `json:"op"`
		Format svc.UnitFormat `json:"format"`
	}{listUnitsOp, format}
	if err := json.NewEncoder(b.wire).Encode(request); err != nil {
		if errors.Is(err, os.ErrDeadlineExceeded) {
			// The read deadline also expires. Keep the slot until the
			// reader has closed the wire and published the loss.
			<-b.done
		} else {
			b.cancel()
		}
		return conn.ExecResult{}, bridgeOffline()
	}
	select {
	case <-b.ctx.Done():
		return conn.ExecResult{}, bridgeOffline()
	case <-b.done:
		return conn.ExecResult{}, bridgeOffline()
	case frame := <-b.frames:
		if err := b.wire.SetDeadline(time.Time{}); err != nil {
			return conn.ExecResult{}, bridgeOffline()
		}
		return b.listResult(frame)
	}
}

func (b *bridge) listResult(frame []byte) (conn.ExecResult, error) {
	var success struct {
		Op     string `json:"op"`
		Exit   int    `json:"exit"`
		Stdout string `json:"stdout"`
		Stderr string `json:"stderr"`
	}
	if decodeFrame(frame, &success, "op", "exit", "stdout", "stderr") &&
		success.Op == listUnitsOp && success.Exit >= 0 && success.Exit <= 255 {
		return conn.ExecResult{Exit: success.Exit, Stdout: []byte(success.Stdout), Stderr: []byte(success.Stderr)}, nil
	}
	var failure struct {
		Op    string `json:"op"`
		Error string `json:"error"`
	}
	if decodeFrame(frame, &failure, "op", "error") && failure.Op == listUnitsOp {
		if err := operationError(failure.Error); err != nil {
			return conn.ExecResult{}, err
		}
	}
	b.cancel()
	return conn.ExecResult{}, apperr.New(apperr.Internal, "invalid reply from the panel bridge")
}

func operationError(code string) error {
	switch code {
	case "cancelled":
		return context.Canceled
	case "deadline":
		return context.DeadlineExceeded
	case "disconnected":
		return bridgeOffline()
	case "denied":
		return apperr.New(apperr.FSPermissionDenied, "panel host refused the operation")
	case "unsupported":
		return conn.ErrUnsupported
	case "truncated":
		return conn.ErrTruncated
	case "failed":
		return apperr.New(apperr.CmdFailed, "panel host could not run the operation")
	default:
		return nil
	}
}
