package fakessh

import (
	"io"
	"testing"

	"github.com/pkg/sftp"
)

// LocalSFTP serves this computer's files over an in-process SFTP server, so
// the code that talks to a server can be tried on real files in a temp folder.
func LocalSFTP(t *testing.T) *sftp.Client {
	t.Helper()
	cr, sw := io.Pipe()
	sr, cw := io.Pipe()
	srv, err := sftp.NewServer(struct {
		io.Reader
		io.WriteCloser
	}{sr, sw})
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan struct{})
	go func() { _ = srv.Serve(); close(served) }()
	c, err := sftp.NewClientPipe(cr, cw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cw.Close() //nolint:errcheck,gosec // test cleanup: the server sees the end of its input
		<-served
		sw.Close() //nolint:errcheck,gosec // and the client the end of its
		c.Close()  //nolint:errcheck,gosec // test cleanup
	})
	return c
}
