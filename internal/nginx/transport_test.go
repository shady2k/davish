package nginx

import (
	"context"
	"errors"
	"testing"

	"davish/internal/apperr"
	"davish/internal/conn"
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
