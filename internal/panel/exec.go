package panel

import (
	"context"
	"strings"
	"unicode/utf8"

	"davish/internal/apperr"
	"davish/internal/conn"
)

const (
	maxCommandBytes = 64 << 10
	maxStdinBytes   = 1 << 20
)

type execArguments struct {
	Argv  []string `json:"argv,omitempty"`
	Line  string   `json:"line,omitempty"`
	Stdin []byte   `json:"stdin,omitempty"`
}

func (b *bridge) Exec(ctx context.Context, req conn.ExecRequest) (conn.ExecResult, error) {
	if (len(req.Argv) == 0) == (req.Line == "") || (len(req.Argv) > 0 && req.Argv[0] == "") {
		return conn.ExecResult{}, apperr.New(apperr.InvalidInput, "expected one command")
	}
	commandBytes := len(req.Line)
	if !utf8.ValidString(req.Line) || strings.ContainsRune(req.Line, 0) {
		return conn.ExecResult{}, apperr.New(apperr.InvalidInput, "command must be UTF-8 without null bytes")
	}
	for _, arg := range req.Argv {
		if !utf8.ValidString(arg) || strings.ContainsRune(arg, 0) {
			return conn.ExecResult{}, apperr.New(apperr.InvalidInput, "command must be UTF-8 without null bytes")
		}
		commandBytes += len(arg) + 1
	}
	if commandBytes > maxCommandBytes || len(req.Stdin) > maxStdinBytes {
		return conn.ExecResult{}, apperr.New(apperr.FSTooLarge, "command input exceeds the panel limit")
	}
	return b.exec(ctx, execArguments{Argv: req.Argv, Line: req.Line, Stdin: req.Stdin})
}

type approvalContextKey struct{}

func approvalAllowed(ctx context.Context) bool {
	approved, _ := ctx.Value(approvalContextKey{}).(bool)
	return approved
}
