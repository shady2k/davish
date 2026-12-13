package conn

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"davish/internal/apperr"
	"davish/internal/shellx"
)

func (t *sshTransport) Exec(ctx context.Context, req ExecRequest) (ExecResult, error) {
	if err := ctx.Err(); err != nil {
		return ExecResult{}, execContextError(err)
	}
	if req.Privilege != "" {
		return ExecResult{}, ErrUnsupported
	}
	line := req.Line
	switch {
	case len(req.Argv) > 0 && line == "":
		line = shellx.Cmd(req.Argv[0], req.Argv[1:]...).String()
	case len(req.Argv) == 0 && line != "":
	default:
		return ExecResult{}, apperr.New(apperr.InvalidInput, "expected one command")
	}
	client, err := t.manager.Client(t.id)
	if err != nil {
		return ExecResult{}, err
	}
	return run(ctx, client, RemoteLine(line), req.Stdin)
}

// RemoteLine is the command line sent to sshd for line, a line written for
// sh. sshd hands it to the user's login shell, which may be zsh (no word
// splitting of $vars) or fish (other syntax altogether), so it runs under
// sh whatever that shell is, with the folders sshd leaves out of PATH.
func RemoteLine(line string) string {
	return shellx.Cmd("sh", "-c", pathSetup("/share")+line).String()
}

// pathDirs hold programs that a command's PATH often lacks: sshd gives it
// a compiled-in PATH, often /usr/bin:/bin, not the one a login shell builds
// from /etc/profile, so Docker in /usr/local/bin (Synology), the sbin
// tools and Entware's /opt/bin were "not installed" (#344, #263). They go
// after the server's own folders, which keep their precedence.
const pathDirs = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/sbin:/opt/bin:/opt/sbin"

// qnapVolumes match the volume roots in a QNAP's /share. App Center apps
// live in a volume's .qpkg, Container Station's docker in its bin (#344).
// Shares are links in /share too and are left out: anyone who can write to
// a share could put a "docker" there.
var qnapVolumes = []string{"CACHEDEV*_DATA", "MD*_DATA", "ZFS*_DATA"}

// pathSetup is the sh that extends PATH, with share standing for /share.
// An unset or empty PATH gains no empty entry, which sh would read as the
// current folder.
func pathSetup(share string) string {
	var globs []string
	for _, v := range qnapVolumes {
		globs = append(globs, shellx.Quote(share)+"/"+v+"/.qpkg/container-station/bin")
	}
	return `PATH="${PATH:+$PATH:}` + pathDirs + `"; ` +
		`for d in ` + strings.Join(globs, " ") + `; do [ -d "$d" ] && PATH="$PATH:$d"; done; export PATH; `
}

// DefaultTimeout bounds a command whose caller set no deadline: nothing a
// service runs should take longer, and a server that never answers must
// not leave a window loading for ever. Longer work sets its own deadline.
const DefaultTimeout = 3 * time.Minute

// run executes line and returns when it finishes or ctx ends, whichever
// comes first. On a timeout it does not wait for the server: closing the
// session can hang as long as the command does (a stuck command, or a
// shell startup file that never returns), so the session is closed in the
// background and the caller gets CMD_TIMEOUT at once.
func run(ctx context.Context, client *ssh.Client, line string, stdin []byte) (ExecResult, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, DefaultTimeout)
		defer cancel()
	}
	type outcome struct {
		res ExecResult
		err error
	}
	done := make(chan outcome, 1)
	var (
		mu        sync.Mutex
		sess      *ssh.Session
		abandoned bool
	)
	go func() {
		// Opening a session is a round trip too, and can hang the same way.
		s, err := client.NewSession()
		if err != nil {
			done <- outcome{err: openSessionError(err)}
			return
		}
		mu.Lock()
		if abandoned {
			mu.Unlock()
			s.Close() //nolint:errcheck,gosec // nobody waits for it
			return
		}
		sess = s
		mu.Unlock()
		defer s.Close() //nolint:errcheck // closed either way
		var stdout, stderr bytes.Buffer
		if stdin != nil {
			s.Stdin = bytes.NewReader(stdin)
		}
		s.Stdout = &stdout
		s.Stderr = &stderr
		if err := s.Start(line); err != nil {
			done <- outcome{err: startExecError(line, err)}
			return
		}
		err = s.Wait()
		res := ExecResult{Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}
		var exit *ssh.ExitError
		switch {
		case err == nil:
			done <- outcome{res: res}
		case errors.As(err, &exit):
			res.Exit = exit.ExitStatus()
			done <- outcome{res: res}
		default:
			done <- outcome{err: apperr.Wrap(apperr.ConnNotConnected, "command did not finish", err)}
		}
	}()

	select {
	case o := <-done:
		if err := ctx.Err(); err != nil {
			return ExecResult{}, execContextError(err)
		}
		return o.res, o.err
	case <-ctx.Done():
		mu.Lock()
		abandoned = true
		if sess != nil {
			go sess.Close() //nolint:errcheck,gosec // may block until the server lets go
		}
		mu.Unlock()
		return ExecResult{}, execContextError(ctx.Err())
	}
}

func execContextError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return apperr.Wrap(apperr.CmdTimeout, "the server did not finish the command in time", err)
	}
	return err
}

func openSessionError(err error) error {
	var refused *ssh.OpenChannelError
	if errors.As(err, &refused) {
		switch refused.Reason {
		case ssh.Prohibited:
			return apperr.Wrap(apperr.FSPermissionDenied, "the server refused the session", err)
		case ssh.UnknownChannelType:
			return ErrUnsupported
		}
	}
	return apperr.Wrap(apperr.ConnNotConnected, "cannot open a session", err)
}

// x/crypto/ssh's Session.Start turns SSH_MSG_CHANNEL_FAILURE into an
// untyped error using the command text. The other Start errors are channel
// errors here, since each command gets a newly opened session.
func startExecError(line string, err error) error {
	if err.Error() == "ssh: command "+line+" failed" {
		return apperr.New(apperr.FSPermissionDenied, "the server refused to execute the command")
	}
	return apperr.Wrap(apperr.ConnNotConnected, "could not start the command", err)
}
