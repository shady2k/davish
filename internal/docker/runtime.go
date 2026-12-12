package docker

import (
	"context"
	"errors"
	"strings"

	"davish/internal/apperr"
	"davish/internal/audit"
	"davish/internal/shellx"
)

// Runtime is the container CLI the Docker app talks to on a server
// (ADR 0039): docker, or podman, whose JSON differs in shape but which the
// parsers read either way.
type Runtime struct {
	// Bin is the command run: "docker" or "podman".
	Bin string `json:"bin"`
	// Podman is set when Bin answers as Podman, a "docker" from the
	// podman-docker package included.
	Podman bool `json:"podman"`
}

// The runtimes a server can have.
var (
	RuntimeDocker = Runtime{Bin: "docker"}
	// RuntimeDockerPodman is "docker" from the podman-docker package.
	RuntimeDockerPodman = Runtime{Bin: "docker", Podman: true}
	RuntimePodman       = Runtime{Bin: "podman", Podman: true}
)

// cmd is the command line running the runtime with args.
func (r Runtime) cmd(args ...string) shellx.Command { return shellx.Cmd(r.Bin, args...) }

// Runtimes is what a server has, and which one the app uses.
type Runtimes struct {
	Available []Runtime `json:"available"`
	Current   Runtime   `json:"current"`
}

// runtimeVersion is an audited CLI read that does not need a running daemon.
// A missing utility is data, and so is a docker socket that refuses the
// read: the CLI is there and the command is retried as root. Transport and
// policy errors remain errors.
func (s *Service) runtimeVersion(ctx context.Context, serverID string, runtime Runtime) (string, bool, error) {
	result, err := s.run.Run(ctx, serverID, app, runtime.cmd("--version"))
	if codeOf(err) == apperr.CmdMissing || (err == nil && result.Exit == 127) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if err := checkExit(result); err != nil {
		// A refused docker socket says the CLI is there and only the
		// socket is root's: the commands run again as root (ADR 0018), so
		// the runtime is present. Such a refusal names docker, never
		// podman (SocketDenied).
		if codeOf(err) == apperr.CmdNeedsRoot && runtime.Bin == RuntimeDocker.Bin {
			return "", true, nil
		}
		return "", false, err
	}
	return string(result.Stdout), true, nil
}

// pick is the runtime to use: the one chosen when the server has it, else
// the first it has; docker when it has none, so errors say docker is missing.
func pick(avail []Runtime, chosen string) Runtime {
	for _, r := range avail {
		if r.Bin == chosen {
			return r
		}
	}
	if len(avail) > 0 {
		return avail[0]
	}
	return RuntimeDocker
}

// Runtimes asks the server which runtimes it has, and says which one the
// app uses for it. Each utility is asked on its own: a server can run
// Podman while its docker probe is refused by policy, and one failed probe
// must not take the other's answer away (ADR 0039).
func (s *Service) Runtimes(ctx context.Context, serverID string) (Runtimes, error) {
	ctx, cancel := audit.WithCommandTimeout(ctx, readTimeout)
	defer cancel()
	dockerVersion, hasDocker, dockerErr := s.runtimeVersion(ctx, serverID, RuntimeDocker)
	_, hasPodman, podmanErr := s.runtimeVersion(ctx, serverID, RuntimePodman)
	avail := []Runtime{}
	if hasDocker {
		if !strings.Contains(strings.ToLower(dockerVersion), "podman") {
			avail = append(avail, RuntimeDocker)
		} else if !hasPodman {
			// A standalone podman-docker wrapper identifies itself as Podman.
			avail = append(avail, RuntimeDockerPodman)
		}
	}
	if hasPodman {
		avail = append(avail, RuntimePodman)
	}
	// With neither utility answering, there is nothing to run a command
	// with: say why, and keep each probe's own reason. A probe that only
	// said "missing" is not a failure and stays data.
	if len(avail) == 0 && (dockerErr != nil || podmanErr != nil) {
		return Runtimes{}, detectionError(dockerErr, podmanErr)
	}
	s.mu.Lock()
	s.avail[serverID] = avail
	cur := pick(avail, s.chosen[serverID])
	s.mu.Unlock()
	return Runtimes{Available: avail, Current: cur}, nil
}

// detectionError says why no runtime could be used, with each probe's own
// reason, and keeps both causes for errors.Is and the log.
func detectionError(dockerErr, podmanErr error) error {
	var (
		code  apperr.Code
		parts []string
	)
	for _, probe := range []struct {
		name string
		err  error
	}{{"docker", dockerErr}, {"podman", podmanErr}} {
		if probe.err == nil {
			continue
		}
		parts = append(parts, probe.name+": "+probeReason(probe.err))
		if code == "" {
			code = codeOf(probe.err)
		}
	}
	if code == "" {
		code = apperr.CmdFailed
	}
	return apperr.Wrap(code, "could not detect a container runtime ("+strings.Join(parts, "; ")+")", errors.Join(dockerErr, podmanErr))
}

// probeReason is the app's own words for a failed probe: a transport's
// internal text never reaches the person.
func probeReason(err error) string {
	var e *apperr.Error
	if errors.As(err, &e) {
		return e.Message
	}
	return "the command could not run"
}

// UseRuntime makes the app use bin ("docker" or "podman") on the server,
// when it has it.
func (s *Service) UseRuntime(serverID, bin string) error {
	if bin != RuntimeDocker.Bin && bin != RuntimePodman.Bin {
		return apperr.New(apperr.InvalidInput, "unknown container runtime")
	}
	s.mu.Lock()
	s.chosen[serverID] = bin
	s.mu.Unlock()
	return nil
}

// Bin is the command the app runs containers with on the server, docker
// or podman, for other apps that reach into a container (the Nginx app).
func (s *Service) Bin(ctx context.Context, serverID string) (string, error) {
	rt, err := s.runtime(ctx, serverID)
	if err != nil {
		return "", err
	}
	return rt.Bin, nil
}

// runtime is the runtime to run a command with on the server, asking the
// server once when the app has not yet. When it cannot tell, it fails:
// guessing docker would serve a Podman server with docker ps and lose the
// reason the probe gave.
func (s *Service) runtime(ctx context.Context, serverID string) (Runtime, error) {
	s.mu.Lock()
	avail, ok := s.avail[serverID]
	chosen := s.chosen[serverID]
	s.mu.Unlock()
	if ok {
		return pick(avail, chosen), nil
	}
	rts, err := s.Runtimes(ctx, serverID)
	if err != nil {
		return Runtime{}, err
	}
	return rts.Current, nil
}
