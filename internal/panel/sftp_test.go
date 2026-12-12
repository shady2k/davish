package panel

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

func TestSFTPRefusesEveryMutation(t *testing.T) {
	// A write cannot need a host bridge. The SFTP server refuses it before
	// resolving the path or constructing any host operation.
	client, err := newSFTP(t.Context(), nil, "/home/panel")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	for _, tt := range []struct {
		name string
		call func() error
	}{
		{"write", func() error { return openWithFlags(client, os.O_WRONLY) }},
		{"read-write", func() error { return openWithFlags(client, os.O_RDWR) }},
		{"create", func() error { return openWithFlags(client, os.O_CREATE) }},
		{"truncate", func() error { return openWithFlags(client, os.O_TRUNC) }},
		{"append", func() error { return openWithFlags(client, os.O_APPEND) }},
		{"mkdir", func() error { return client.Mkdir("target") }},
		{"remove", func() error { return client.Remove("target") }},
		{"rmdir", func() error { return client.RemoveDirectory("target") }},
		{"rename", func() error { return client.Rename("target", "other") }},
		{"posix-rename", func() error { return client.PosixRename("target", "other") }},
		{"chmod", func() error { return client.Chmod("target", 0o600) }},
		{"chown", func() error { return client.Chown("target", 1, 1) }},
		{"chtimes", func() error { return client.Chtimes("target", time.Unix(10, 0), time.Unix(10, 0)) }},
		{"truncate-existing", func() error { return client.Truncate("target", 0) }},
		{"symlink", func() error { return client.Symlink("target", "other") }},
		{"hardlink", func() error { return client.Link("target", "other") }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(); !errors.Is(err, os.ErrPermission) {
				t.Fatalf("mutation error = %v, want permission denied", err)
			}
		})
	}
}

func openWithFlags(client *sftp.Client, flags int) error {
	f, err := client.OpenFile("target", flags)
	if err == nil {
		_ = f.Close()
	}
	return err
}
