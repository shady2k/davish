package audit

import (
	"context"
	"slices"
	"testing"

	"davish/internal/conn"
	"davish/internal/shellx"
)

type commandTransport struct{ req conn.ExecRequest }

func (t *commandTransport) Exec(_ context.Context, req conn.ExecRequest) (conn.ExecResult, error) {
	t.req = req
	return conn.ExecResult{Exit: 3}, nil
}

func (*commandTransport) SFTP() conn.FileOps { return nil }

func TestRunnerAuditsTransportCommands(t *testing.T) {
	transport := new(commandTransport)
	r := NewRunner(conn.TransportFor(func(string) conn.Transport { return transport }), New(&recorder{}))
	ctx := t.Context()
	cmd := shellx.Cmd("program", "two words")
	if res, err := r.Run(ctx, "s", "test", cmd); err != nil || res.Exit != 3 {
		t.Fatalf("result = %+v, %v", res, err)
	}
	if !slices.Equal(transport.req.Argv, []string{"program", "two words"}) || transport.req.Line != "" {
		t.Fatalf("unexpected transport request: %+v", transport.req)
	}
	if _, err := r.RunInput(ctx, "s", "test", "program -", []byte("work")); err != nil {
		t.Fatal(err)
	}
	got := r.log.Entries()
	if len(got) != 2 || got[0].Command != cmd.String() || got[1].Command != "program -" || !got[1].Input {
		t.Fatalf("audit entries = %+v", got)
	}
}
