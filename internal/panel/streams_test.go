package panel

import (
	"bufio"
	"errors"
	"io"
	"testing"

	"davish/internal/conn"
	"davish/internal/svc"
)

func TestStreamAndFiniteReplyShareConnection(t *testing.T) {
	b, peer := servePeer(t, bridgeVersion)
	t.Cleanup(func() { _ = peer.Close() })
	in := bufio.NewReader(peer)
	expect := func(want string) {
		t.Helper()
		got, err := in.ReadString('\n')
		if err != nil || got != want+"\n" {
			t.Fatalf("received %q (%v), want %s", got, err, want)
		}
	}
	send := func(frame string) {
		t.Helper()
		if _, err := io.WriteString(peer, frame+"\n"); err != nil {
			t.Fatal(err)
		}
	}

	stream, err := b.openStream("logs.follow", followArgs{Kind: "journal"})
	if err != nil {
		t.Fatal(err)
	}
	expect(`{"op":"stream.open","id":1,"kind":"logs.follow","args":{"kind":"journal","target":"","asRoot":false}}`)
	result := make(chan error, 1)
	go func() {
		_, err := b.Exec(t.Context(), conn.ExecRequest{Action: conn.SystemdListUnits{Format: string(svc.UnitsJSON)}})
		result <- err
	}()
	expect(`{"op":"exec","id":2,"action":"systemd.list-units","args":{"format":"json"}}`)
	send(`{"op":"stream.data","id":1,"data":"bG9nCg=="}`)
	send(`{"op":"exec","id":2,"exit":0,"stdout":"W10=","stderr":""}`)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	r := &streamReader{ctx: t.Context(), done: b.done, s: stream}
	var data [4]byte
	if _, err := io.ReadFull(r, data[:]); err != nil || string(data[:]) != "log\n" {
		t.Fatalf("stream data = %q, %v", data, err)
	}
	b.cancelStream(stream)
	expect(`{"op":"stream.cancel","id":1}`)
	send(`{"op":"stream.end","id":1,"error":"operation_failed"}`)
	if _, err := r.Read(data[:]); err == nil || errors.Is(err, io.EOF) {
		t.Fatalf("terminal error = %v", err)
	}
}
