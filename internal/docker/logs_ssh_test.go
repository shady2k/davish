package docker

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"davish/internal/audit"
	"davish/internal/conn"
	"davish/internal/fakessh"
	"davish/internal/platform"
	"davish/internal/store"
)

type logHost store.Server

func (s logHost) Server(context.Context, string) (store.Server, error) { return store.Server(s), nil }

func (logHost) Get(string, store.SecretKind) (string, error) { return "test-password", nil }
func (logHost) Emit(string, any)                             {}

func TestDockerLogsAcrossSSHKeepAllLargeLines(t *testing.T) {
	const lineSize = 100 << 10
	data := make([]byte, 0, (lineSize+1)*LogLines)
	for range LogLines {
		data = append(data, []byte("2026-12-08T12:00:00Z ")...)
		data = append(data, bytes.Repeat([]byte{'x'}, lineSize)...)
		data = append(data, '\n')
	}
	host := fakessh.Start(t, func(ch ssh.Channel, req *ssh.Request) {
		if req.Type != "exec" {
			_ = req.Reply(false, nil)
			return
		}
		_ = req.Reply(true, nil)
		if strings.Contains(fakessh.Command(req), "logs --tail") {
			if _, err := io.Copy(ch, bytes.NewReader(data)); err != nil {
				t.Error(err)
			}
		}
		fakessh.Exit(ch, 0)
	})
	addr, portStr, err := net.SplitHostPort(host.Addr)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}
	hk := conn.NewHostKeys(filepath.Join(t.TempDir(), "known_hosts"))
	if err := hk.Add(host.Addr, host.HostKey); err != nil {
		t.Fatal(err)
	}
	dest := logHost{ID: "stand", Host: addr, Port: port, User: "tester", Auth: store.AuthPassword}
	t.Setenv("SSH_AUTH_SOCK", "")
	m := conn.NewManager(dest, dest, hk, dest, slog.Default(), conn.Options{
		DetectPlatform: func(context.Context, *ssh.Client) platform.OS { return "" },
	})
	t.Cleanup(m.Close)
	if err := m.Connect(t.Context(), "stand"); err != nil {
		t.Fatal(err)
	}
	docker := New(audit.NewRunner(m, audit.New(dest)))
	docker.avail["stand"] = []Runtime{RuntimeDocker}
	got, err := docker.Logs(t.Context(), "stand", "container")
	if err != nil || len(got.Lines) != LogLines {
		t.Fatalf("docker logs: %d lines for %d wire bytes, err = %v", len(got.Lines), len(data), err)
	}
	for _, line := range got.Lines {
		if len(line.Text) != lineSize {
			t.Fatalf("line held %d of %d bytes", len(line.Text), lineSize)
		}
	}
	t.Logf("retained %d lines and %d bytes of log text (%d SSH bytes)", len(got.Lines), len(got.Lines)*lineSize, len(data))
}
