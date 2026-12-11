package sshkeys

import (
	"context"
	"testing"

	"davish/internal/apperr"
	"davish/internal/conn"
)

type keyTransport struct {
	conn.Transport
	files conn.FileOps
}

func (t keyTransport) SFTP() conn.FileOps { return t.files }

type disconnectedKeyFiles struct {
	conn.FileOps
	statErr, listErr, readErr error
}

func (f disconnectedKeyFiles) Stat(context.Context, string) (conn.FileInfo, error) {
	return conn.FileInfo{Path: "/home/test"}, f.statErr
}

func (f disconnectedKeyFiles) List(context.Context, string) ([]conn.FileInfo, error) {
	return nil, f.listErr
}

func (f disconnectedKeyFiles) Read(context.Context, string, conn.ReadOptions) (conn.ReadResult, error) {
	return conn.ReadResult{}, f.readErr
}

type keyHosts struct {
	conn.TransportSource
}

func (keyHosts) LoginKeys(context.Context, string) ([]string, error) { return nil, nil }

func TestKeysReportDisconnectedHost(t *testing.T) {
	lost := apperr.New(apperr.ConnNotConnected, "SSH connection lost")
	for _, tc := range []struct {
		name       string
		files      disconnectedKeyFiles
		authorized bool
	}{
		{name: "authorized home", files: disconnectedKeyFiles{statErr: lost}, authorized: true},
		{name: "server home", files: disconnectedKeyFiles{statErr: lost}},
		{name: "server listing", files: disconnectedKeyFiles{listErr: lost}},
		{name: "authorized read", files: disconnectedKeyFiles{readErr: lost}, authorized: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hosts := keyHosts{conn.TransportFor(func(string) conn.Transport { return keyTransport{files: tc.files} })}
			s := New(hosts, nil, nil)
			var err error
			if tc.authorized {
				_, err = s.Authorized(t.Context(), "s")
			} else {
				_, err = s.ServerKeys(t.Context(), "s")
			}
			if !isCode(err, apperr.ConnNotConnected) {
				t.Fatalf("Keys returned %v, want %s", err, apperr.ConnNotConnected)
			}
		})
	}
}
