package logs

import (
	"context"

	"davish/internal/conn"
)

// NewWithTransport follows launcher-owned logs without a separate SSH session.
func NewWithTransport(source conn.TransportSource) *Service {
	return &Service{transport: source}
}

// Follow reads one launcher-owned stream using the stock line parser.
// The calling binding owns delivery and the request's lifetime.
func (s *Service) Follow(ctx context.Context, id string, src Source, asRoot bool, line func(string) error) error {
	if _, err := Command(src); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	reader, err := conn.OpenStream(ctx, s.transport, id, conn.LogsFollow{
		Kind: src.Kind, Target: src.Target, AsRoot: asRoot,
	})
	if err != nil {
		return err
	}
	defer reader.Close() //nolint:errcheck // releases the stream
	var sendErr error
	err = ReadLines(reader, func(value string) {
		if sendErr == nil && ctx.Err() == nil {
			sendErr = line(value)
			if sendErr != nil {
				cancel()
			}
		}
	})
	if sendErr != nil {
		return sendErr
	}
	return err
}
