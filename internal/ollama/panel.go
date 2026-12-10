package ollama

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strconv"

	"davish/internal/apperr"
	"davish/internal/shellx"
)

// NewPanel uses the launcher-owned command transport for the local Ollama API.
func NewPanel(run Runner, emit Emitter) *Service {
	s := New(nil, run, nil, emit, Options{})
	s.panel = true
	return s
}

func (s *Service) panelRequest(ctx context.Context, serverID, host string, port int, method, path string, body any) (*http.Response, error) {
	if host != "localhost" && !net.ParseIP(host).IsLoopback() {
		return nil, apperr.New(apperr.PlatformUnsupported, "The panel can reach Ollama only on the local host's loopback interface.")
	}
	args := []string{
		"curl", "--disable", "--noproxy", "*", "--silent", "--show-error",
		"--write-out", "\n%{http_code}", "--request", method,
	}
	var input []byte
	if body != nil {
		var err error
		input, err = json.Marshal(body)
		if err != nil {
			return nil, apperr.Wrap(apperr.Internal, "encode Ollama request", err)
		}
		args = append(args, "--header", "Content-Type: application/json", "--data-binary", "@-")
	}
	args = append(args, "--", baseURL(host, port)+path)
	result, err := s.run.RunInput(ctx, serverID, app, shellx.Cmd(args[0], args[1:]...).String(), input)
	if err != nil {
		return nil, err
	}
	if result.Exit != 0 {
		return nil, apperr.New(apperr.OllamaUnreachable, "Ollama did not answer on the local host.")
	}
	// The last line is curl's status trailer. The payload can itself contain newlines.
	n := bytes.LastIndexByte(result.Stdout, '\n')
	if n < 0 {
		return nil, notOllama(hostPort(host, port))
	}
	payload, status := result.Stdout[:n], result.Stdout[n+1:]
	code, err := strconv.Atoi(string(status))
	if err != nil || len(status) != 3 || code < 100 || code > 599 {
		return nil, notOllama(hostPort(host, port))
	}
	return &http.Response{StatusCode: code, Body: io.NopCloser(bytes.NewReader(payload))}, nil
}

func panelStreamingUnavailable() error {
	return apperr.New(apperr.PlatformUnsupported, "Ollama pulls and chat require a streaming HTTP connection. The panel bridge supports finite commands for Ollama.")
}
