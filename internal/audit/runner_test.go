package audit

import (
	"bytes"
	"context"
	"log/slog"
	"slices"
	"strings"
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

// "Copy details" puts recent log lines into messages people paste into
// public issues, so a token in a clone URL must not reach the log.
func TestCloneLogHasNoToken(t *testing.T) {
	var buf bytes.Buffer
	r := NewRunner(conn.TransportFor(func(string) conn.Transport { return new(commandTransport) }), nil)
	r.LogTo(slog.New(slog.NewTextHandler(&buf, nil)))

	line := "git clone -- 'https://ghp_SECRETTOKEN:x-oauth@github.com/o/r.git' /srv/r" //nolint:gosec // test fixture, not a credential
	if _, err := r.RunLine(context.Background(), "s", "git", line); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "SECRETTOKEN") || strings.Contains(buf.String(), "x-oauth") {
		t.Fatalf("log has the token: %s", buf.String())
	}
	if !strings.Contains(buf.String(), "github.com/o/r.git") {
		t.Fatalf("log lost the URL: %s", buf.String())
	}
}

func TestRedactURL(t *testing.T) {
	for in, want := range map[string]string{
		"git clone https://tok@host/a.git":   "git clone https://***@host/a.git",
		"git clone 'https://u:p@host/a.git'": "git clone 'https://***@host/a.git'",
		"git clone ssh://git@host/a.git":     "git clone ssh://***@host/a.git",
		"ls /srv/a@b":                        "ls /srv/a@b",
	} {
		if got := redactURL(in); got != want {
			t.Errorf("redactURL(%q) = %q, want %q", in, got, want)
		}
	}
}
