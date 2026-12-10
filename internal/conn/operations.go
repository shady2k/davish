package conn

import (
	"context"
	"io"
)

// StreamAction selects a long-running operation on the same bound host.
type StreamAction interface{ streamAction() }

// LogsFollow selects a journal, file or container log to follow.
type LogsFollow struct {
	Kind   string `json:"kind"`
	Target string `json:"target"`
	AsRoot bool   `json:"asRoot"`
}

// MonitorSample collects telemetry from the selected remote host.
type MonitorSample struct{}

func (LogsFollow) streamAction()    {}
func (MonitorSample) streamAction() {}

// StreamTransport is the optional streaming capability of a transport.
// Reads unblock on cancellation. Close releases the host stream.
type StreamTransport interface {
	Transport
	OpenStream(context.Context, StreamAction) (io.ReadCloser, error)
}

// OpenStream resolves the capability of the selected transport.
func OpenStream(ctx context.Context, source TransportSource, id string, action StreamAction) (io.ReadCloser, error) {
	if transport, ok := source.Transport(id).(StreamTransport); ok {
		return transport.OpenStream(ctx, action)
	}
	return nil, ErrUnsupported
}
