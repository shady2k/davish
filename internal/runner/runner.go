// Package runner defines how Davish runs one-shot commands.
package runner

import (
	"context"

	"davish/internal/shellx"
)

// Result is what a finished command printed and how it exited.
type Result struct {
	Stdout []byte
	Stderr []byte
	Exit   int
}

// CommandRunner executes commands built by shellx. A nonzero command exit
// belongs in Result.Exit; errors mean the command could not run or finish.
type CommandRunner interface {
	Run(ctx context.Context, serverID, app string, cmd shellx.Command) (Result, error)
}

// LineRunner executes a line already rendered by shellx.
type LineRunner interface {
	RunLine(ctx context.Context, serverID, app, line string) (Result, error)
}

// InputRunner executes a shellx-rendered line with standard input.
type InputRunner interface {
	RunInput(ctx context.Context, serverID, app, line string, stdin []byte) (Result, error)
}

// ShellRunner executes commands and rendered lines.
type ShellRunner interface {
	CommandRunner
	LineRunner
}

// Runner is the command source used by the desktop composition.
type Runner interface {
	ShellRunner
	InputRunner
}
