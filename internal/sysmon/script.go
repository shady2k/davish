package sysmon

import (
	"bytes"
	"context"
	"fmt"
	"runtime"
	"strings"

	"golang.org/x/crypto/ssh"

	"davish/internal/apperr"
	"davish/internal/audit"
	"davish/internal/platform"
)

// runScript runs a fixed script once and returns its @@sections. Like the
// collector, the script goes in on stdin so the login shell does not matter.
func runScript(ctx context.Context, client *ssh.Client, tg target, script string) (map[string][]string, error) {
	command, stdin := tg.launch(script)
	sess, err := client.NewSession()
	if err != nil {
		return nil, fmt.Errorf("open session: %w", err)
	}
	defer sess.Close() //nolint:errcheck // closed either way

	stop := context.AfterFunc(ctx, func() { sess.Close() }) //nolint:errcheck,gosec // unblocks Output
	defer stop()

	sess.Stdin = strings.NewReader(stdin)
	out, err := sess.Output(command)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, fmt.Errorf("run script: %w", err)
	}
	return NewReader(bytes.NewReader(out)).sections()
}

// details uses the launcher-bound host when the desktop does not own an SSH client.
func (s *Service) details(ctx context.Context, id, feature string, script func(target) string) (map[string][]string, error) {
	if s.opts.Transport != nil {
		// The bridge's remote monitor collector serves Linux hosts. Local
		// details still run on the selected local host, through the launcher.
		os := platform.Linux
		if s.opts.Local != nil {
			os = platform.OS(runtime.GOOS)
		}
		tg, ok := targetFor(os)
		if !ok {
			return nil, apperr.New(apperr.PlatformUnsupported, feature+" are not available for this OS")
		}
		line, stdin := tg.launch(script(tg))
		result, err := audit.NewRunner(s.opts.Transport, nil).RunInput(ctx, id, "monitor", line, []byte(stdin))
		if err != nil {
			return nil, err
		}
		if result.Exit != 0 {
			return nil, apperr.New(apperr.CmdFailed, "the selected host could not provide "+feature)
		}
		return NewReader(bytes.NewReader(result.Stdout)).sections()
	}
	os := s.clients.WaitPlatform(ctx, id)
	client, err := s.clients.Client(id)
	if err != nil {
		return nil, err
	}
	tg, ok := targetFor(os)
	if !ok {
		return nil, apperr.New(apperr.PlatformUnsupported, feature+" are not available for this OS")
	}
	return runScript(ctx, client, tg, script(tg))
}
