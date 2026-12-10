package cron

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"davish/internal/audit"
	"davish/internal/conn"
)

type shellRoot struct{ sh string }

func (r shellRoot) Run(ctx context.Context, _, _, line string, _ []byte) (audit.Result, error) {
	out, err := exec.CommandContext(ctx, r.sh, "-c", line).Output() //nolint:gosec // generated command on a temp file
	return audit.Result{Stdout: out}, err
}

func (shellRoot) State(context.Context, string) (string, error) { return "", nil }

func TestPrivilegedReadRejectsPartialCrontab(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX file paths")
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("requires a POSIX shell")
	}
	path := filepath.Join(t.TempDir(), "crontab")
	s := &Service{root: shellRoot{sh}}
	for _, size := range []int{maxCrontabBytes, maxCrontabBytes + 1} {
		want := strings.Repeat("a", size)
		if err := os.WriteFile(path, []byte(want), 0o600); err != nil {
			t.Fatal(err)
		}
		got, _, err := s.readAsRoot(t.Context(), "host", path)
		if size == maxCrontabBytes {
			if err != nil || got != want {
				t.Fatalf("complete read length = %d, error = %v", len(got), err)
			}
		} else if !errors.Is(err, conn.ErrTruncated) || got != "" {
			t.Fatalf("truncated read returned %d bytes, error = %v", len(got), err)
		}
	}
}
