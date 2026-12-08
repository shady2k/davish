//go:build integration

package docker_test

import (
	"strings"
	"testing"

	"davish/internal/audit"
	"davish/internal/conn"
	"davish/internal/docker"
	"davish/internal/testsshd"
)

func TestStackIconUsesSelectedHostTransport(t *testing.T) {
	manager, id := testsshd.Connect(t)
	dir := testsshd.Run(t, manager, id, "mktemp -d /tmp/davish-icon.XXXXXX")
	if !strings.HasPrefix(dir, "/tmp/davish-icon.") || strings.ContainsAny(dir, " \n\t'") {
		t.Fatalf("unexpected fixture directory %q", dir)
	}
	t.Cleanup(func() { testsshd.Run(t, manager, id, "rm -f -- "+dir+"/favicon.svg && rmdir -- "+dir) })
	testsshd.Run(t, manager, id, `printf '%s' '<svg xmlns="http://www.w3.org/2000/svg"><circle r="1"/></svg>' > `+dir+"/favicon.svg")
	selected := conn.TransportFor(func(host string) conn.Transport {
		if host != "selected" {
			t.Fatalf("asked for host %q", host)
		}
		return manager.Transport(id)
	})
	service := docker.New(audit.NewRunner(selected, nil))
	service.UseConns(selected)
	icon, err := service.StackIcon(t.Context(), "selected", dir)
	if err != nil || !strings.HasPrefix(icon.Icon, "data:image/svg+xml;base64,") {
		t.Fatalf("compose icon was not read from selected host: %+v, %v", icon, err)
	}
	t.Log("read favicon from the selected host's existing SSH connection via FileOps")
}
