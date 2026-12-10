package panel

import (
	"context"
	"io"

	"davish/internal/apperr"
	"davish/internal/conn"
)

const (
	streamLimit  = 4
	streamChunks = 8
	maxChunkSize = 32 << 10
)

// Each stream has its own bounded queue. The reader must never wait for
// the browser on this queue because it also receives finite replies.
type activeStream struct {
	id     uint32
	chunks chan []byte
	ended  chan struct{}
	err    error // published by closing ended
	cancel bool  // guarded by bridge.streamMu
}

func (b *bridge) OpenStream(ctx context.Context, action conn.StreamAction) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var kind string
	switch action.(type) {
	case conn.LogsFollow:
		kind = "logs.follow"
	case conn.MonitorSample:
		kind = "monitor.sample"
	default:
		return nil, conn.ErrUnsupported
	}
	s, err := b.openStream(kind, action)
	if err != nil {
		return nil, err
	}
	return &boundStream{streamReader: streamReader{ctx: ctx, done: b.done, s: s}, bridge: b}, nil
}

type boundStream struct {
	streamReader
	bridge *bridge
}

func (r *boundStream) Close() error {
	r.bridge.cancelStream(r.s)
	return nil
}

func (b *bridge) openStream(kind string, args any) (*activeStream, error) {
	id := b.nextRequestID()
	if id == 0 {
		return nil, bridgeOffline()
	}
	s := &activeStream{id: id, chunks: make(chan []byte, streamChunks), ended: make(chan struct{})}
	b.streamMu.Lock()
	if len(b.streams) >= streamLimit {
		b.streamMu.Unlock()
		return nil, apperr.New(apperr.FSTooLarge, "too many active panel streams")
	}
	b.streams[s.id] = s
	b.streamMu.Unlock()
	out := struct {
		Op   string `json:"op"`
		ID   uint32 `json:"id"`
		Kind string `json:"kind"`
		Args any    `json:"args"`
	}{"stream.open", s.id, kind, args}
	if err := b.send(b.ctx, out); err != nil {
		return nil, err
	}
	return s, nil
}

func (b *bridge) cancelStream(s *activeStream) {
	b.streamMu.Lock()
	if _, ok := b.streams[s.id]; !ok || s.cancel {
		b.streamMu.Unlock()
		return
	}
	s.cancel = true
	b.streamMu.Unlock()
	b.sendCancel(s.id)
}

func (b *bridge) sendCancel(id uint32) {
	_ = b.send(b.ctx, struct {
		Op string `json:"op"`
		ID uint32 `json:"id"`
	}{"stream.cancel", id})
}

func (b *bridge) receiveStream(op string, id uint32, frame []byte) bool {
	b.streamMu.Lock()
	s := b.streams[id]
	if s == nil {
		b.streamMu.Unlock()
		return false
	}
	defer b.streamMu.Unlock()
	switch op {
	case "stream.data":
		var chunk struct {
			Op   string `json:"op"`
			ID   uint32 `json:"id"`
			Data []byte `json:"data"`
		}
		if !decodeFrame(frame, &chunk, "op", "id", "data") || len(chunk.Data) == 0 || len(chunk.Data) > maxChunkSize {
			return false
		}
		if s.cancel {
			return true
		}
		select {
		case s.chunks <- chunk.Data:
		default:
			s.err = apperr.New(apperr.CmdFailed, "panel stream output exceeded the buffer")
			close(s.ended)
			s.cancel = true
			go b.sendCancel(s.id)
		}
	case "stream.end":
		var end struct {
			Op    string `json:"op"`
			ID    uint32 `json:"id"`
			Error string `json:"error"`
		}
		if !decodeFrame(frame, &end, "op", "id") {
			if !decodeFrame(frame, &end, "op", "id", "error") {
				return false
			}
			if operationError(end.Error) == nil {
				return false
			}
		}
		delete(b.streams, id)
		select {
		case <-s.ended:
		default:
			s.err = operationError(end.Error)
			close(s.ended)
		}
	}
	return true
}

type streamReader struct {
	ctx   context.Context
	done  <-chan struct{}
	s     *activeStream
	chunk []byte
}

func (r *streamReader) Read(out []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if len(r.chunk) == 0 {
		select {
		case r.chunk = <-r.s.chunks:
		default:
			select {
			case r.chunk = <-r.s.chunks:
			case <-r.ctx.Done():
				return 0, r.ctx.Err()
			case <-r.done:
				return 0, bridgeOffline()
			case <-r.s.ended:
				select {
				case r.chunk = <-r.s.chunks:
				default:
					if r.s.err != nil {
						return 0, r.s.err
					}
					return 0, io.EOF
				}
			}
		}
	}
	n := copy(out, r.chunk)
	r.chunk = r.chunk[n:]
	return n, nil
}
