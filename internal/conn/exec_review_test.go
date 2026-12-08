package conn

import (
	"bytes"
	"errors"
	"io"
	"os"
	"sync/atomic"
	"testing"

	"golang.org/x/crypto/ssh"

	"davish/internal/apperr"
	"davish/internal/fakessh"
)

func TestExecRefusalLeavesConnectionUsable(t *testing.T) {
	var calls atomic.Int32
	host := fakessh.Start(t, func(ch ssh.Channel, req *ssh.Request) {
		if req.Type != "exec" {
			return
		}
		accept := calls.Add(1) > 1
		_ = req.Reply(accept, nil)
		if accept {
			fakessh.Exit(ch, 0)
		}
	})
	client := host.Dial(t)
	_, err := run(t.Context(), client, "one", nil)
	var app *apperr.Error
	if !errors.As(err, &app) || app.Code != apperr.FSPermissionDenied {
		t.Errorf("refusal = %v", err)
	}
	if _, err := run(t.Context(), client, "two", nil); err != nil {
		t.Fatalf("same SSH connection could not run a command: %v", err)
	}
	_ = client.Close()
	_, err = run(t.Context(), client, "three", nil)
	if !errors.As(err, &app) || app.Code != apperr.ConnNotConnected {
		t.Fatalf("closed connection = %v", err)
	}
}

func TestExecKeepsLargeCommandOutput(t *testing.T) {
	line := append(bytes.Repeat([]byte{'x'}, 100<<10), '\n')
	const lines = 200
	host := fakessh.Start(t, func(ch ssh.Channel, req *ssh.Request) {
		if req.Type != "exec" {
			return
		}
		_ = req.Reply(true, nil)
		for range lines {
			if _, err := io.Copy(ch, bytes.NewReader(line)); err != nil {
				t.Error(err)
				break
			}
		}
		fakessh.Exit(ch, 0)
	})
	res, err := run(t.Context(), host.Dial(t), "docker logs", nil)
	if err != nil || len(res.Stdout) != lines*len(line) {
		t.Fatalf("received %d of %d bytes, err = %v", len(res.Stdout), lines*len(line), err)
	}
}

func TestFileMode(t *testing.T) {
	if got := fileMode(0o107755); got != os.ModeSetuid|os.ModeSetgid|os.ModeSticky|0o755 {
		t.Errorf("fileMode = %v", got)
	}
}
