package audit

import (
	"context"
	"log/slog"
	"regexp"
	"time"

	"davish/internal/conn"
	"davish/internal/shellx"
)

// Result is the transport's completed command response.
type Result = conn.ExecResult

// CommandRunner is the audited command interface used by services.
type CommandRunner interface {
	Run(context.Context, string, string, shellx.Command) (Result, error)
	RunLine(context.Context, string, string, string) (Result, error)
}

// Runner runs one-shot commands on servers and records each one in the
// log, so services cannot run a command the user does not get to see.
type Runner struct {
	transport conn.TransportSource
	log       *Log
	// slog, when set, gets every command too, for the support log file.
	slog *slog.Logger
}

// LogTo also writes every command, its exit and duration to l. Only the
// command line is written: never its input or output.
func (r *Runner) LogTo(l *slog.Logger) { r.slog = l }

// NewRunner records into log. It may be nil when the launcher owns auditing.
func NewRunner(transport conn.TransportSource, log *Log) *Runner {
	return &Runner{transport: transport, log: log}
}

// Run executes cmd on serverID for app. A non-zero exit is not an error:
// it is in Result.Exit for the caller to interpret. The error is set only
// when the command could not run or finish.
func (r *Runner) Run(ctx context.Context, serverID, app string, cmd shellx.Command) (Result, error) {
	return r.exec(ctx, serverID, app, cmd.String(), conn.ExecRequest{Argv: cmd.Args()})
}

// RunLine is Run for a command line already rendered by shellx, such as
// shellx.InDir or a few commands joined with &&. It must never contain
// text that did not go through shellx.
func (r *Runner) RunLine(ctx context.Context, serverID, app, line string) (Result, error) {
	return r.RunInput(ctx, serverID, app, line, nil)
}

// RunInput is RunLine with stdin, such as a new crontab for "crontab -".
// Only the command line is recorded, never the input.
func (r *Runner) RunInput(ctx context.Context, serverID, app, line string, stdin []byte) (Result, error) {
	return r.exec(ctx, serverID, app, line, conn.ExecRequest{Line: line, Stdin: stdin})
}

// RunPrivileged asks the panel host to authorize one literal command.
func (r *Runner) RunPrivileged(ctx context.Context, serverID, app string, cmd shellx.Command, privilege conn.ExecPrivilege, stdin []byte) (Result, error) {
	return r.exec(ctx, serverID, app, cmd.String(), conn.ExecRequest{Argv: cmd.Args(), Privilege: privilege, Stdin: stdin})
}

func (r *Runner) exec(ctx context.Context, serverID, app, line string, req conn.ExecRequest) (Result, error) {
	transport := r.transport.Transport(serverID)
	if transport == nil {
		return Result{}, conn.ErrUnsupported
	}
	start := time.Now()
	res, err := transport.Exec(ctx, req)
	exit := res.Exit
	if err != nil {
		exit = -1
	}
	if r.slog != nil {
		attrs := []any{"server", serverID, "app", app, "exit", exit, "ms", time.Since(start).Milliseconds(), "cmd", clip(redactURL(line))}
		if err != nil {
			attrs = append(attrs, "err", err.Error())
			r.slog.Warn("command failed", attrs...)
		} else {
			r.slog.Info("command", attrs...)
		}
	}
	if r.log != nil {
		r.log.Add(Entry{
			Time:     start.UnixMilli(),
			ServerID: serverID,
			App:      app,
			Command:  line,
			Exit:     exit,
			DurMs:    time.Since(start).Milliseconds(),
			Mutating: IsChanging(ctx),
			Input:    len(req.Stdin) > 0 && !passwordStdin(ctx),
		})
	}
	return res, err
}

// userinfo matches the user:token part of a URL in a command line.
var userinfo = regexp.MustCompile(`(://)[^/@\s'"]+@`)

// redactURL hides the user:token part of any URL in s, so a clone URL
// with a token does not reach the log.
func redactURL(s string) string {
	return userinfo.ReplaceAllString(s, "${1}***@")
}

func clip(s string) string {
	if len(s) > 300 {
		return s[:300] + "…"
	}
	return s
}
