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
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"davish/internal/apperr"
	"davish/internal/conn"
)

const (
	bridgeVersion = "davish-panel-v4"
	execOp        = "exec"
	logsSearchOp  = "logs.search"
	systemdAct    = "systemd.act"
	systemdRemove = "systemd.remove"
	// A bounded Logs history can carry 500 lines of 4,000 bytes before
	// base64 encoding. Leave room for its stderr and frame fields.
	maxFrame = 4 << 20
	// A missing terminal reply means the peer can no longer be used.
	// Allow time to drain after the HTTP handler's deadline.
	execReplyTimeout = panelBindingTimeout + 5*time.Second
)

type bridge struct {
	ctx        context.Context
	cancel     context.CancelFunc
	wire       net.Conn
	done       chan struct{}
	slot       chan struct{}
	searchSlot chan struct{}
	replyMu    sync.Mutex
	badReply   atomic.Bool
	replies    map[uint32]chan []byte
	local      bool // authenticated launcher identifies the selected host
	nextID     atomic.Uint32
	writeMu    sync.Mutex
	streamMu   sync.Mutex
	streams    map[uint32]*activeStream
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
		ctx: ctx, cancel: cancel, wire: wire,
		done: make(chan struct{}), slot: make(chan struct{}, 1), searchSlot: make(chan struct{}, 1),
		replies: make(map[uint32]chan []byte), streams: make(map[uint32]*activeStream),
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

func (b *bridge) transportSource() conn.TransportSource {
	return conn.TransportFor(func(id string) conn.Transport {
		if id != panelHostID {
			return nil
		}
		return b
	})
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
		Op       string `json:"op"`
		Version  string `json:"version"`
		HostKind string `json:"hostKind"`
	}
	if b.wire.SetDeadline(time.Now().Add(5*time.Second)) != nil ||
		json.NewEncoder(b.wire).Encode(hello) != nil || !scan.Scan() ||
		!decodeFrame(scan.Bytes(), &reply, "op", "version", "hostKind") || reply.Op != hello.Op || reply.Version != bridgeVersion ||
		(reply.HostKind != "local" && reply.HostKind != "ssh") ||
		b.wire.SetDeadline(time.Time{}) != nil {
		return errors.New("panel bridge handshake requires " + bridgeVersion + " and a valid host kind")
	}
	b.local = reply.HostKind == "local"
	return nil
}

func (b *bridge) receive(scan *bufio.Scanner) {
	defer close(b.done)
	defer b.wire.Close() //nolint:errcheck // no more exchanges
	defer func() {
		if !errors.Is(scan.Err(), os.ErrDeadlineExceeded) {
			b.cancel()
		}
	}()
	for scan.Scan() {
		frame := scan.Bytes()
		var head struct {
			Op string `json:"op"`
			ID uint32 `json:"id"`
		}
		if json.Unmarshal(frame, &head) != nil {
			return
		}
		switch head.Op {
		case execOp, "file.home", "file.list", "file.stat", "file.lstat", "file.readlink", "file.read", "file.write", "file.mkdir", "file.rename", "file.access":
			if !b.deliverReply(head.ID, frame) {
				b.badReply.Store(true)
				return
			}
		case "stream.data", "stream.end":
			if !b.receiveStream(head.Op, head.ID, frame) {
				return
			}
		default:
			return
		}
	}
}

func (b *bridge) deliverReply(id uint32, frame []byte) bool {
	b.replyMu.Lock()
	reply := b.replies[id]
	delete(b.replies, id)
	b.replyMu.Unlock()
	if reply == nil {
		return false
	}
	reply <- bytes.Clone(frame)
	return true
}

func (b *bridge) nextRequestID() uint32 {
	id := b.nextID.Add(1)
	if id == 0 {
		b.cancel()
	}
	return id
}

func (b *bridge) send(frame any) error {
	b.writeMu.Lock()
	defer b.writeMu.Unlock()
	if b.wire.SetWriteDeadline(time.Now().Add(5*time.Second)) != nil ||
		json.NewEncoder(b.wire).Encode(frame) != nil {
		b.cancel()
		return bridgeOffline()
	}
	return nil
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

type execRequest struct {
	Op     string `json:"op"`
	ID     uint32 `json:"id"`
	Action string `json:"action,omitempty"`
	Args   any    `json:"args"`
}

func (b *bridge) exec(ctx context.Context, action string, args any) (conn.ExecResult, error) {
	var result conn.ExecResult
	err := b.request(ctx, execRequest{Op: execOp, Action: action, Args: args}, func(frame []byte, id uint32) error {
		var err error
		result, err = b.execResult(frame, id)
		return err
	})
	if err != nil {
		return conn.ExecResult{}, err
	}
	return result, nil
}

// request bounds ordinary exchanges and history searches independently.
// A cancelled call drains its terminal reply before releasing its slot.
func (b *bridge) request(ctx context.Context, request execRequest, decode func([]byte, uint32) error) error {
	slot := b.slot
	if request.isHistorySearch() {
		slot = b.searchSlot
	}
	select {
	case slot <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	case <-b.ctx.Done():
		return bridgeOffline()
	case <-b.done:
		return bridgeOffline()
	}
	if err := ctx.Err(); err != nil {
		<-slot
		return err
	}
	result := make(chan error, 1)
	go func() {
		defer func() { <-slot }()
		request.ID = b.nextRequestID()
		if request.ID == 0 {
			result <- bridgeOffline()
			return
		}
		frame, err := b.exchange(ctx, request)
		if err == nil {
			err = decode(frame, request.ID)
		}
		result <- err
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case r := <-result:
		if err := ctx.Err(); err != nil {
			return err
		}
		return r
	}
}

func (r execRequest) isHistorySearch() bool {
	return r.Op == execOp && r.Action == logsSearchOp
}

func (r execRequest) awaitsApproval() bool {
	switch r.Op {
	case "file.write", "file.mkdir", "file.rename":
		return true
	case execOp:
		return r.Action == systemdAct || r.Action == systemdRemove
	default:
		return false
	}
}

func (b *bridge) exchange(ctx context.Context, request execRequest) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case <-b.ctx.Done():
		return nil, bridgeOffline()
	case <-b.done:
		return nil, bridgeOffline()
	default:
	}
	reply := make(chan []byte, 1)
	b.replyMu.Lock()
	b.replies[request.ID] = reply
	b.replyMu.Unlock()
	defer func() {
		b.replyMu.Lock()
		delete(b.replies, request.ID)
		b.replyMu.Unlock()
	}()
	if err := b.send(request); err != nil {
		return nil, err
	}
	// The launcher owns the deadline for approval and execution. The
	// short read watchdog must never cut the bridge during confirmation.
	var deadline <-chan time.Time
	if !request.awaitsApproval() {
		timer := time.NewTimer(execReplyTimeout)
		defer timer.Stop()
		deadline = timer.C
	}
	var stopped <-chan struct{}
	if request.isHistorySearch() {
		stopped = ctx.Done()
	}
	for {
		select {
		case <-stopped:
			stopped = nil
			if err := b.send(struct {
				Op string `json:"op"`
				ID uint32 `json:"id"`
			}{"exec.cancel", request.ID}); err != nil {
				return nil, err
			}
		case <-b.ctx.Done():
			return nil, b.replyError()
		case <-b.done:
			return nil, b.replyError()
		case <-deadline:
			// Retire the wire and keep HTTP available to report the loss.
			_ = b.wire.SetReadDeadline(time.Now())
			<-b.done
			return nil, bridgeOffline()
		case frame := <-reply:
			return frame, nil
		}
	}
}

func (b *bridge) replyError() error {
	if b.badReply.Load() {
		return apperr.New(apperr.Internal, "invalid reply from the panel bridge")
	}
	return bridgeOffline()
}

func (b *bridge) execResult(frame []byte, id uint32) (conn.ExecResult, error) {
	var success struct {
		Op     string `json:"op"`
		ID     uint32 `json:"id"`
		Exit   int    `json:"exit"`
		Stdout []byte `json:"stdout"`
		Stderr []byte `json:"stderr"`
	}
	if decodeFrame(frame, &success, "op", "id", "exit", "stdout", "stderr") &&
		success.Op == execOp && success.ID == id && success.Exit >= 0 && success.Exit <= 255 {
		return conn.ExecResult{Exit: success.Exit, Stdout: success.Stdout, Stderr: success.Stderr}, nil
	}
	var failure struct {
		Op    string `json:"op"`
		ID    uint32 `json:"id"`
		Error string `json:"error"`
	}
	if decodeFrame(frame, &failure, "op", "id", "error") && failure.Op == execOp && failure.ID == id {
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
	case "disconnected":
		return bridgeOffline()
	case "policy_denied":
		return apperr.New(apperr.PanelPolicyDenied, "panel host refused the operation")
	case "unsupported_operation":
		return conn.ErrUnsupported
	case "output_truncated":
		return conn.ErrTruncated
	case "helper_unavailable":
		return apperr.New(apperr.ConnUnreachable, "the host helper is unavailable")
	case "utility_unavailable":
		return apperr.New(apperr.CmdMissing, "a required host utility or service manager is unavailable")
	case "version_conflict":
		return apperr.New(apperr.FSStale, "the host state changed before the operation could run")
	case "not_found":
		return apperr.New(apperr.NotFound, "the host resource no longer exists")
	case "limit_exceeded":
		return apperr.New(apperr.FSTooLarge, "the panel operation exceeded its size limit")
	case "operation_failed":
		return apperr.New(apperr.CmdFailed, "panel host could not run the operation")
	default:
		return nil
	}
}
