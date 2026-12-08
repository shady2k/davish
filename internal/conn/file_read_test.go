package conn

import (
	"errors"
	"io"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"davish/internal/apperr"
	"davish/internal/fakessh"
)

type countStats struct {
	sftp.FileLister
	calls atomic.Int32
}

func (f *countStats) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	if r.Method == "Stat" {
		f.calls.Add(1)
	}
	return f.FileLister.Filelist(r)
}

func testFileOps(t *testing.T) (FileOps, *countStats) {
	t.Helper()
	mem := sftp.InMemHandler()
	stats := &countStats{FileLister: mem.FileList}
	mem.FileList = stats
	host := fakessh.Start(t, func(ch ssh.Channel, req *ssh.Request) {
		if req.Type != "subsystem" {
			_ = req.Reply(false, nil)
			return
		}
		_ = req.Reply(true, nil)
		_ = sftp.NewRequestServer(ch, mem).Serve()
		_ = ch.Close()
	}).Dial(t)
	sc, err := openSFTP(host, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sc.Close() })
	f, err := sc.OpenFile("/crontab", os.O_CREATE|os.O_WRONLY)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(f, "job"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	manager := &Manager{conns: map[string]*link{"test": {state: StateConnected, client: host, sftp: sc}}}
	return manager.Transport("test").SFTP(), stats
}

func TestBufferedReadRequestsMetadataOnlyWhenNeeded(t *testing.T) {
	files, stats := testFileOps(t)
	span := &ByteRange{Length: 20}
	got, err := files.Read(t.Context(), "/crontab", ReadOptions{Range: span})
	if err != nil || string(got.Data) != "job" || stats.calls.Load() != 0 {
		t.Fatalf("plain read = %q, %v, metadata requests = %d", got.Data, err, stats.calls.Load())
	}
	got, err = files.Read(t.Context(), "/crontab", ReadOptions{Range: span, Metadata: true})
	if err != nil || got.Info.Version.Size != 3 || stats.calls.Load() != 1 {
		t.Fatalf("versioned read = %+v, %v, metadata requests = %d", got.Info, err, stats.calls.Load())
	}
}

func TestVersionedWriteUsesAtomicReplacement(t *testing.T) {
	files, _ := testFileOps(t)
	original, err := files.Read(t.Context(), "/crontab", ReadOptions{Metadata: true})
	if err != nil {
		t.Fatal(err)
	}
	saved, err := files.Write(t.Context(), "/crontab", []byte("new job"), original.Info.Version)
	if err != nil || saved.Version.Size != 7 {
		t.Fatalf("save = %+v, %v", saved, err)
	}
	_, err = files.Write(t.Context(), "/crontab", []byte("stale"), original.Info.Version)
	var failure *apperr.Error
	if !errors.As(err, &failure) || failure.Code != apperr.FSChanged {
		t.Fatalf("stale save = %v", err)
	}
	read, err := files.Read(t.Context(), "/crontab", ReadOptions{})
	if err != nil || string(read.Data) != "new job" {
		t.Fatalf("read = %q, %v", read.Data, err)
	}
}
