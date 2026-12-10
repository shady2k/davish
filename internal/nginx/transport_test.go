package nginx

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"path"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"davish/internal/apperr"
	"davish/internal/conn"
	"davish/internal/fakessh"
	"davish/internal/store"
)

type offlineFiles struct {
	conn.FileOps
	err error
}

func (f offlineFiles) Stat(context.Context, string) (conn.FileInfo, error) {
	return conn.FileInfo{}, f.err
}

func (f offlineFiles) List(context.Context, string) ([]conn.FileInfo, error) {
	return nil, f.err
}

type fileHost struct {
	conn.Transport
	files conn.FileOps
}

func (h fileHost) SFTP() conn.FileOps { return h.files }

func TestSitePlansKeepConnectionError(t *testing.T) {
	closed := apperr.New(apperr.ConnNotConnected, "SSH connection lost")
	host := conn.TransportFor(func(string) conn.Transport {
		return fileHost{files: offlineFiles{err: closed}}
	})
	s := New(nil, host, discard{})
	if cfg, err := s.Options(t.Context(), "s"); !errors.Is(err, closed) {
		t.Errorf("options after disconnect = %+v, %v", cfg, err)
	}
	if plan, err := s.PlanToggle(t.Context(), "s", "example", true); !errors.Is(err, closed) {
		t.Errorf("toggle after disconnect = %+v, %v", plan, err)
	}
}

type linkLister interface {
	sftp.LstatFileLister
	sftp.ReadlinkFileLister
}

type linkRequests struct {
	linkLister
	lstat, readlink atomic.Int32
}

const enabledShop = DirEnabled + "/shop"

func (l *linkRequests) Lstat(req *sftp.Request) (sftp.ListerAt, error) {
	if req.Filepath == enabledShop {
		l.lstat.Add(1)
	}
	return l.linkLister.Lstat(req)
}

func (l *linkRequests) Readlink(p string) (string, error) {
	if p == enabledShop {
		l.readlink.Add(1)
	}
	return l.linkLister.Readlink(p)
}

type testHost struct{ server store.Server }

func (h testHost) Server(context.Context, string) (store.Server, error) { return h.server, nil }

func (testHost) Get(string, store.SecretKind) (string, error) { return "test-password", nil }

func TestListUsesOneSFTPMetadataExchangePerEnabledLink(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "")
	handlers := sftp.InMemHandler()
	lister, ok := handlers.FileList.(linkLister)
	if !ok {
		t.Fatal("SFTP fixture must support LSTAT and READLINK")
	}
	requests := &linkRequests{linkLister: lister}
	handlers.FileList = requests
	peer := fakessh.Start(t, func(ch ssh.Channel, req *ssh.Request) {
		if req.Type != "subsystem" {
			_ = req.Reply(false, nil)
			return
		}
		_ = req.Reply(true, nil)
		_ = sftp.NewRequestServer(ch, handlers).Serve()
		_ = ch.Close()
	})
	host, rawPort, err := net.SplitHostPort(peer.Addr)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(rawPort)
	if err != nil {
		t.Fatal(err)
	}
	keys := conn.NewHostKeys(filepath.Join(t.TempDir(), "known_hosts"))
	if err := keys.Add(peer.Addr, peer.HostKey); err != nil {
		t.Fatal(err)
	}
	saved := testHost{server: store.Server{ID: "s", Host: host, Port: port, User: "u", Auth: store.AuthPassword}}
	manager := conn.NewManager(saved, saved, keys, discard{}, slog.New(slog.NewTextHandler(io.Discard, nil)), conn.Options{})
	t.Cleanup(manager.Close)
	if err := manager.Connect(t.Context(), "s"); err != nil {
		t.Fatal(err)
	}

	seed, err := manager.StreamSFTP("s")
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{DirAvailable, DirEnabled} {
		if err := seed.MkdirAll(dir); err != nil {
			t.Fatal(err)
		}
	}
	f, err := seed.Create(path.Join(DirAvailable, "shop"))
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := io.WriteString(f, "server { server_name shop.test; }")
	if err := errors.Join(writeErr, f.Close()); err != nil {
		t.Fatal(err)
	}
	if err := seed.Symlink(path.Join(DirAvailable, "shop"), enabledShop); err != nil {
		t.Fatal(err)
	}

	sites, err := New(nil, manager, discard{}).List(t.Context(), "s")
	if err != nil || len(sites) != 1 || !sites[0].Enabled || !sites[0].Toggleable {
		t.Fatalf("enabled shop = %+v, err %v", sites, err)
	}
	if stat, link := requests.lstat.Load(), requests.readlink.Load(); stat != 1 || link != 1 {
		t.Fatalf("enabled shop sent LSTAT=%d READLINK=%d, want one each", stat, link)
	}
}
