package panel

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"davish/internal/audit"
)

const remoteLinePrefix = "sh -c "

// unwrapRemoteLine accepts only the shell-word encoding emitted by RemoteLine.
// The comparison against a re-encoded command also rejects appended shell
// syntax and derives the PATH prelude from its upstream owner.
func unwrapRemoteLine(wrapped string) (string, error) {
	invalid := errors.New("unexpected audit command encoding")
	word, ok := strings.CutPrefix(wrapped, remoteLinePrefix)
	if !ok {
		return "", invalid
	}
	prelude, ok := decodeShellWord(strings.TrimPrefix(audit.RemoteLine(""), remoteLinePrefix))
	payload, valid := decodeShellWord(word)
	line, found := strings.CutPrefix(payload, prelude)
	if !ok || !valid || !found || audit.RemoteLine(line) != wrapped {
		return "", invalid
	}
	return line, nil
}

func decodeShellWord(word string) (string, bool) {
	var decoded strings.Builder
	for len(word) > 0 {
		switch word[0] {
		case '\'':
			run, rest, ok := strings.Cut(word[1:], "'")
			if !ok {
				return "", false
			}
			decoded.WriteString(run)
			word = rest
		case '\\':
			if len(word) < 2 || (word[1] != '\\' && word[1] != '\'') {
				return "", false
			}
			decoded.WriteByte(word[1])
			word = word[2:]
		default:
			return "", false
		}
	}
	return decoded.String(), true
}

type commandResult struct {
	Op     string  `json:"op"`
	Exit   uint8   `json:"exit"`
	Stdout []byte  `json:"stdout"`
	Stderr []byte  `json:"stderr"`
	Error  Failure `json:"error"`
}

// RunRoot runs a panel command through the host's protected exec flow.
func (b *Bridge) RunRoot(ctx context.Context, line string, stdin []byte) (audit.Result, error) {
	reply, err := b.execCommand(ctx, line, stdin, "root")
	return audit.Result{Stdout: reply.Stdout, Stderr: reply.Stderr, Exit: int(reply.Exit)}, err
}

func (b *Bridge) execCommand(ctx context.Context, line string, stdin []byte, privilege string) (commandResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	raw, err := b.request(ctx, "exec", struct {
		Line      string `json:"line"`
		Stdin     []byte `json:"stdin,omitempty"`
		Privilege string `json:"privilege,omitempty"`
	}{line, stdin, privilege})
	if err != nil {
		return commandResult{}, err
	}
	var reply commandResult
	if json.Unmarshal(raw, &reply) != nil || reply.Op != "exec" {
		return commandResult{}, errors.New("invalid reply from the panel command service")
	}
	if reply.Error != "" {
		return commandResult{}, reply.Error
	}
	return reply, nil
}

// SSH creates one in-process client for a binding call. Report records any
// command error before the upstream SSH caller reduces it to an exit status.
func (b *Bridge) SSH(ctx context.Context, report func(error)) (*ssh.Client, error) {
	return b.ssh(ctx, report, unwrapRemoteLine)
}

// MonitorSSH adapts the upstream Linux system views, whose fixed scripts are
// passed on stdin. The remote collector still uses FollowMonitor.
func (b *Bridge) MonitorSSH(ctx context.Context, report func(error)) (*ssh.Client, error) {
	if b.HostKind() != "ssh" {
		return nil, Failure("unsupported_operation")
	}
	return b.ssh(ctx, report, func(command string) (string, error) {
		if command != "sh -s" {
			return "", errors.New("unexpected system monitor command")
		}
		return command, nil
	})
}

func (b *Bridge) ssh(ctx context.Context, report func(error), decode func(string) (string, error)) (*ssh.Client, error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		return nil, err
	}
	serverConfig := &ssh.ServerConfig{NoClientAuth: true}
	serverConfig.AddHostKey(signer)
	clientConfig := &ssh.ClientConfig{
		User: "panel", HostKeyCallback: ssh.FixedHostKey(signer.PublicKey()),
	}
	client, server := net.Pipe()
	stop := context.AfterFunc(ctx, func() { _ = client.Close() })
	_ = client.SetDeadline(time.Now().Add(wireTimeout))
	go func() {
		defer stop()
		defer func() { _ = server.Close() }()
		conn, channels, requests, err := ssh.NewServerConn(bufferSSH(server), serverConfig)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		go ssh.DiscardRequests(requests)
		for incoming := range channels {
			if incoming.ChannelType() != "session" {
				_ = incoming.Reject(ssh.UnknownChannelType, "panel only accepts SSH sessions")
				continue
			}
			channel, requests, err := incoming.Accept()
			if err == nil {
				go b.serveCommand(ctx, channel, requests, report, decode)
			}
		}
	}()
	conn, channels, requests, err := ssh.NewClientConn(bufferSSH(client), "panel", clientConfig)
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	_ = client.SetDeadline(time.Time{})
	return ssh.NewClient(conn, channels, requests), nil
}

// SSH peers can both write before either reads during negotiation. Queue
// packets in each direction to provide the buffering net.Pipe lacks.
func bufferSSH(conn net.Conn) net.Conn {
	pipe := &sshPipe{Conn: conn, packets: make(chan []byte, 8), done: make(chan struct{})}
	go pipe.flush()
	return pipe
}

type sshPipe struct {
	net.Conn
	packets chan []byte
	done    chan struct{}
	once    sync.Once
}

func (c *sshPipe) Write(p []byte) (int, error) {
	select {
	case <-c.done:
		return 0, net.ErrClosed
	case c.packets <- bytes.Clone(p):
		return len(p), nil
	}
}

func (c *sshPipe) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if err != nil {
		_ = c.Close()
	}
	return n, err
}

func (c *sshPipe) Close() error {
	c.once.Do(func() { close(c.done) })
	return c.Conn.Close()
}

func (c *sshPipe) flush() {
	defer func() { _ = c.Close() }()
	for {
		select {
		case <-c.done:
			return
		case p := <-c.packets:
			if _, err := c.Conn.Write(p); err != nil {
				return
			}
		}
	}
}

func (b *Bridge) serveCommand(ctx context.Context, ch ssh.Channel, requests <-chan *ssh.Request, report func(error), decode func(string) (string, error)) {
	defer func() { _ = ch.Close() }()
	for req := range requests {
		var payload struct{ Line string }
		if req.Type != "exec" || ssh.Unmarshal(req.Payload, &payload) != nil {
			_ = req.Reply(false, nil)
			continue
		}
		if err := req.Reply(true, nil); err != nil {
			return
		}
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		go func() {
			for req := range requests {
				if req.Type == "signal" {
					cancel()
				}
				_ = req.Reply(false, nil)
			}
			cancel()
		}()
		line, err := decode(payload.Line)
		var result commandResult
		if err == nil {
			result, err = b.runSSHCommand(ctx, ch, line)
		}
		if err != nil {
			if report != nil {
				report(err)
			}
			result.Exit = 255
		}
		_, _ = ch.Write(result.Stdout)
		_, _ = ch.Stderr().Write(result.Stderr)
		_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(result.Exit)}))
		return
	}
}

func (b *Bridge) runSSHCommand(ctx context.Context, input io.Reader, line string) (commandResult, error) {
	const maxStdin = 1 << 20
	stdin, err := io.ReadAll(io.LimitReader(input, maxStdin+1))
	if err != nil {
		return commandResult{}, err
	}
	if len(stdin) > maxStdin {
		return commandResult{}, Failure("limit_exceeded")
	}
	return b.execCommand(ctx, line, stdin, "")
}
