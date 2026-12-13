// Package panel connects an embedded Davish panel to the host selected by nocx.
package panel

import (
	"bufio"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	wireVersion = "davish-panel-v6"
	maxFrame    = 4 << 20
	wireTimeout = 5 * time.Second
)

// Failure is a structured refusal from nocx. The detailed policy reason
// goes to the operator through nocx's notification surface.
type Failure string

func (f Failure) Error() string { return string(f) }

type bridgeRequest struct {
	Op   string `json:"op"`
	ID   uint32 `json:"id"`
	Kind string `json:"kind,omitempty"`
	Args any    `json:"args,omitempty"`
}

type bridgeReply struct {
	Op    string          `json:"op"`
	ID    uint32          `json:"id"`
	Value json.RawMessage `json:"value,omitempty"`
	Error Failure         `json:"error,omitempty"`
}

// Bridge is one authenticated connection to the selected host.
type Bridge struct {
	conn net.Conn
	kind string
	done chan struct{}

	write   sync.Mutex
	mu      sync.Mutex
	next    uint32
	pending map[uint32]chan<- []byte
	streams map[uint32]*subscription
}

// Dial authenticates the launcher's private socket before returning a bridge.
func Dial(ctx context.Context, socket, token string) (*Bridge, error) {
	if !filepath.IsAbs(socket) || filepath.Clean(socket) != socket {
		return nil, errors.New("panel bridge requires an absolute socket path")
	}
	dir, err := os.Lstat(filepath.Dir(socket))
	if err != nil || !dir.IsDir() || dir.Mode().Perm() != 0o700 {
		return nil, errors.New("panel bridge requires a private socket directory")
	}
	entry, err := os.Lstat(socket)
	if err != nil || entry.Mode()&os.ModeSocket == 0 || entry.Mode().Perm() != 0o600 {
		return nil, errors.New("panel bridge requires a private Unix socket")
	}
	if decoded, err := hex.DecodeString(token); err != nil || len(decoded) != 32 {
		return nil, errors.New("panel bridge requires a launch token")
	}
	conn, err := (&net.Dialer{Timeout: wireTimeout}).DialContext(ctx, "unix", socket)
	if err != nil {
		return nil, fmt.Errorf("connect panel bridge: %w", err)
	}
	return authenticate(ctx, conn, token)
}

func authenticate(ctx context.Context, conn net.Conn, token string) (*Bridge, error) {
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	ready := false
	defer func() {
		if !ready {
			stop()
			_ = conn.Close()
		}
	}()
	if err := conn.SetDeadline(time.Now().Add(wireTimeout)); err != nil {
		return nil, err
	}
	scan := bufio.NewScanner(conn)
	scan.Buffer(make([]byte, 4096), maxFrame)
	hello := map[string]string{"op": "hello", "version": wireVersion, "token": token}
	if err := json.NewEncoder(conn).Encode(hello); err != nil {
		return nil, fmt.Errorf("send panel handshake: %w", err)
	}
	var reply struct {
		Op       string `json:"op"`
		Version  string `json:"version"`
		HostKind string `json:"hostKind"`
	}
	if !scan.Scan() || json.Unmarshal(scan.Bytes(), &reply) != nil ||
		reply.Op != "hello" || reply.Version != wireVersion ||
		(reply.HostKind != "ssh" && reply.HostKind != "local") {
		return nil, errors.New("incompatible panel handshake, expected " + wireVersion)
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return nil, err
	}
	b := &Bridge{
		conn: conn, kind: reply.HostKind, done: make(chan struct{}),
		pending: make(map[uint32]chan<- []byte),
		streams: make(map[uint32]*subscription),
	}
	go b.receive(scan, stop)
	ready = true
	return b, nil
}

// HostKind is the launcher-authenticated host kind, either ssh or local.
func (b *Bridge) HostKind() string { return b.kind }

// Done is closed when nocx ends the launch connection.
func (b *Bridge) Done() <-chan struct{} { return b.done }

// Close ends the authenticated connection.
func (b *Bridge) Close() error { return b.conn.Close() }

func (b *Bridge) receive(scan *bufio.Scanner, stop func() bool) {
	defer close(b.done)
	defer stop()
	defer func() { _ = b.Close() }()
	for scan.Scan() {
		frame := scan.Bytes()
		var head struct {
			ID uint32
		}
		if json.Unmarshal(frame, &head) != nil || head.ID == 0 {
			return
		}
		b.mu.Lock()
		if stream := b.streams[head.ID]; stream != nil {
			stream.deliver(frame)
			b.mu.Unlock()
			continue
		}
		reply := b.pending[head.ID]
		delete(b.pending, head.ID)
		b.mu.Unlock()
		if reply != nil {
			reply <- append([]byte(nil), frame...)
		}
	}
}

func (b *Bridge) send(ctx context.Context, req bridgeRequest) error {
	b.write.Lock()
	defer b.write.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	deadline := time.Now().Add(wireTimeout)
	if earlier, ok := ctx.Deadline(); ok && earlier.Before(deadline) {
		deadline = earlier
	}
	if err := b.conn.SetWriteDeadline(deadline); err != nil {
		return err
	}
	if err := json.NewEncoder(b.conn).Encode(req); err != nil {
		// A partial frame makes the connection unusable.
		_ = b.Close()
		return err
	}
	return nil
}

func (b *Bridge) request(ctx context.Context, op string, args any) ([]byte, error) {
	return b.exchange(ctx, bridgeRequest{Op: op, Args: args})
}

func (b *Bridge) exchange(ctx context.Context, req bridgeRequest) ([]byte, error) {
	reply := make(chan []byte, 1)
	b.mu.Lock()
	b.next++
	id := b.next
	if id == 0 {
		_ = b.Close()
		b.mu.Unlock()
		return nil, io.ErrClosedPipe
	}
	b.pending[id] = reply
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.pending, id)
		b.mu.Unlock()
	}()
	req.ID = id
	if err := b.send(ctx, req); err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		switch req.Op {
		case "exec", "file.search", "file.remove":
			_ = b.send(context.WithoutCancel(ctx), bridgeRequest{Op: req.Op + ".cancel", ID: id})
		case "stream.open":
			_ = b.send(context.WithoutCancel(ctx), bridgeRequest{Op: "stream.cancel", ID: id})
		}
		return nil, ctx.Err()
	case frame := <-reply:
		return frame, ctx.Err()
	case <-b.done:
		select {
		case frame := <-reply:
			return frame, ctx.Err()
		default:
			return nil, io.ErrClosedPipe
		}
	}
}
