package panel

import (
	"context"
	"encoding/json"
	"errors"
	"io"
)

type streamFrame struct {
	Op    string  `json:"op"`
	Data  []byte  `json:"data"`
	Error Failure `json:"error"`
}

type subscription struct {
	frames   chan streamFrame
	overflow chan struct{}
	stopped  bool
}

// deliver runs under the bridge mutex. A slow subscriber loses only its own
// stream and cannot stop replies to other bindings.
func (s *subscription) deliver(raw []byte) {
	if s.stopped {
		return
	}
	var frame streamFrame
	if json.Unmarshal(raw, &frame) != nil {
		frame.Op = ""
	}
	select {
	case s.frames <- frame:
		s.stopped = frame.Op != "stream.data"
	default:
		s.stopped = true
		close(s.overflow)
	}
}

// FollowMonitor consumes the existing remote monitor.sample stream.
func (b *Bridge) FollowMonitor(ctx context.Context, emit func([]byte) error) error {
	if b.HostKind() != "ssh" {
		return Failure("unsupported_operation")
	}
	return b.follow(ctx, "monitor.sample", struct{}{}, emit)
}

// FollowLogs consumes the launcher-authorized log stream for the bound host.
func (b *Bridge) FollowLogs(ctx context.Context, kind, target string, asRoot bool, emit func([]byte) error) error {
	args := struct {
		Kind   string `json:"kind"`
		Target string `json:"target"`
		AsRoot bool   `json:"asRoot"`
	}{kind, target, asRoot}
	return b.follow(ctx, "logs.follow", args, emit)
}

func (b *Bridge) follow(ctx context.Context, kind string, args any, emit func([]byte) error) error {
	s := &subscription{frames: make(chan streamFrame, 32), overflow: make(chan struct{})}
	b.mu.Lock()
	b.next++
	id := b.next
	if id == 0 {
		_ = b.Close()
		b.mu.Unlock()
		return io.ErrClosedPipe
	}
	b.streams[id] = s
	b.mu.Unlock()
	opened, ended := false, false
	defer func() {
		b.mu.Lock()
		delete(b.streams, id)
		b.mu.Unlock()
		if opened && !ended {
			_ = b.send(context.WithoutCancel(ctx), bridgeRequest{Op: "stream.cancel", ID: id})
		}
	}()
	if err := b.send(ctx, bridgeRequest{Op: "stream.open", ID: id, Kind: kind, Args: args}); err != nil {
		return err
	}
	opened = true
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.overflow:
			return Failure("limit_exceeded")
		case <-b.done:
			return io.ErrClosedPipe
		case frame := <-s.frames:
			switch frame.Op {
			case "stream.data":
				if err := emit(frame.Data); err != nil {
					return err
				}
			case "stream.end":
				ended = true
				if frame.Error != "" {
					return frame.Error
				}
				return nil
			default:
				return errors.New("invalid reply from the panel stream service")
			}
		}
	}
}
