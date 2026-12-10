package sysmon

import (
	"bytes"
	"context"
	"fmt"

	"davish/internal/apperr"
	"davish/internal/conn"
)

func (s *Service) details(ctx context.Context, serverID string, kind conn.MonitorReport) (map[string][]string, error) {
	if s.opts.Transport != nil {
		transport := s.opts.Transport.Transport(serverID)
		if transport == nil {
			return nil, conn.ErrUnsupported
		}
		res, err := transport.Exec(ctx, conn.ExecRequest{Action: kind})
		if err != nil {
			return nil, err
		}
		if res.Exit != 0 {
			return nil, apperr.New(apperr.CmdFailed, "the selected host could not produce the monitor report")
		}
		sections, err := NewReader(bytes.NewReader(res.Stdout)).sections()
		if err != nil {
			return nil, apperr.Wrap(apperr.CmdFailed, "invalid monitor report", err)
		}
		return sections, nil
	}
	os := s.clients.WaitPlatform(ctx, serverID)
	client, err := s.clients.Client(serverID)
	if err != nil {
		return nil, err
	}
	tg, ok := targetFor(os)
	var script, report string
	switch kind {
	case conn.MonitorInfo:
		script, report = tg.info, "system info"
	case conn.MonitorProcesses:
		script, report = tg.procs, "processes"
	case conn.MonitorGPUProcesses:
		script, report = tg.gpuProcs, "GPU processes"
	default:
		return nil, conn.ErrUnsupported
	}
	if !ok {
		return nil, apperr.New(apperr.PlatformUnsupported, fmt.Sprintf("%s are not available for this OS", report))
	}
	sections, err := runScript(ctx, client, tg, script)
	if err != nil {
		return nil, apperr.Wrap(apperr.Internal, "could not read "+report, err)
	}
	return sections, nil
}
