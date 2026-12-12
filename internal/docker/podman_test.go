package docker

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"davish/internal/apperr"
	"davish/internal/audit"
	"davish/internal/conn"
)

// The podman-* fixtures are the real output of Podman 4.9.3 on Ubuntu
// 24.04 for the commands the Docker app runs (ADR 0039).

func TestParsePSPodman(t *testing.T) {
	now := time.Date(2026, 12, 2, 16, 0, 0, 0, time.UTC)
	list, err := parsePS(read(t, "podman-ps.jsonl"), now)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 4 {
		t.Fatalf("got %d containers", len(list))
	}
	byName := map[string]Container{}
	for _, c := range list {
		byName[c.Name] = c
	}
	web := byName["web"]
	if web.Image != "docker.io/library/nginx:alpine" || web.Ports != "0.0.0.0:8080->80/tcp" ||
		web.Command != "nginx -g daemon off;" || web.Status != "Created" || !strings.HasSuffix(web.RunningFor, " ago") {
		t.Errorf("web = %+v", web)
	}
	idle := byName["idle"]
	if !strings.HasPrefix(idle.Status, "Exited (1) ") || idle.Ports != "" {
		t.Errorf("idle = %+v", idle)
	}
	// podman-compose writes docker compose's labels too.
	app := byName["proj_app_1"]
	if app.Project != "proj" || app.Service != "app" || app.ProjectDir != "/proj" || app.ProjectFile != "compose.yml" {
		t.Errorf("compose container = %+v", app)
	}
	if web.Created == "" {
		t.Error("created should be written as docker writes it")
	}
}

func TestParseImagesPodman(t *testing.T) {
	now := time.Date(2026, 12, 2, 16, 0, 0, 0, time.UTC)
	imgs, counted, err := parseImages(read(t, "podman-images.jsonl"), now)
	if err != nil {
		t.Fatal(err)
	}
	if !counted || len(imgs) != 2 {
		t.Fatalf("counted %v, %d images", counted, len(imgs))
	}
	// Newest first, as with docker.
	nginx := imgs[0]
	if nginx.Repository != "docker.io/library/nginx" || nginx.Tag != "alpine" || nginx.Size != 69876264 ||
		nginx.Containers != 1 || nginx.Dangling || nginx.CreatedAgo == "" || nginx.Created == "" {
		t.Errorf("nginx = %+v", nginx)
	}
	if imgs[1].Containers != 3 {
		t.Errorf("alpine = %+v", imgs[1])
	}
}

func TestParseImageDetailPodman(t *testing.T) {
	d, err := parseImageDetail(read(t, "podman-image-detail.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Layers) == 0 || d.Layers[len(d.Layers)-1].Size == 0 || len(d.Cmd) == 0 || d.Cmd[0] != "nginx" {
		t.Errorf("detail = %+v", d)
	}
}

type runtimeTransport struct {
	conn.Transport
	exec func(conn.ExecRequest) (conn.ExecResult, error)
}

func (t runtimeTransport) Exec(_ context.Context, request conn.ExecRequest) (conn.ExecResult, error) {
	return t.exec(request)
}

func TestRuntimesUseFixedVersionReads(t *testing.T) {
	for _, tc := range []struct {
		name, dockerVersion, podmanVersion string
		want                               []Runtime
	}{
		{name: "docker", dockerVersion: "Docker version 27.3.1", want: []Runtime{RuntimeDocker}},
		{name: "podman", podmanVersion: "podman version 4.9.3", want: []Runtime{RuntimePodman}},
		{name: "both", dockerVersion: "Docker version 27.3.1", podmanVersion: "podman version 4.9.3", want: []Runtime{RuntimeDocker, RuntimePodman}},
		{name: "deduplicate wrapper", dockerVersion: "podman version 4.9.3", podmanVersion: "podman version 4.9.3", want: []Runtime{RuntimePodman}},
		{name: "wrapper only", dockerVersion: "podman version 4.9.3", want: []Runtime{RuntimeDockerPodman}},
		{name: "neither"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var seen []string
			transport := runtimeTransport{exec: func(request conn.ExecRequest) (conn.ExecResult, error) {
				if len(request.Argv) != 2 || request.Argv[1] != "--version" || request.Line != "" || len(request.Stdin) != 0 {
					t.Fatalf("expected one structured version read, got %+v", request)
				}
				bin := request.Argv[0]
				seen = append(seen, bin)
				switch bin {
				case "docker":
					if tc.dockerVersion != "" {
						return conn.ExecResult{Stdout: []byte(tc.dockerVersion)}, nil
					}
					return conn.ExecResult{Exit: 127}, nil // standalone SSH command missing
				case "podman":
					if tc.podmanVersion != "" {
						return conn.ExecResult{Stdout: []byte(tc.podmanVersion)}, nil
					}
					return conn.ExecResult{}, apperr.New(apperr.CmdMissing, "utility unavailable from helper")
				default:
					t.Fatalf("unexpected utility %q", bin)
					return conn.ExecResult{}, nil
				}
			}}
			service := New(audit.NewRunner(conn.TransportFor(func(string) conn.Transport { return transport }), nil))
			got, err := service.Runtimes(t.Context(), "bound")
			if err != nil || !slices.Equal(got.Available, tc.want) || got.Current != pick(tc.want, "") ||
				!slices.Equal(seen, []string{"docker", "podman"}) {
				t.Fatalf("runtimes = %+v, %v, commands = %v; want %v", got, err, seen, tc.want)
			}
		})
	}
}

func TestRuntimesReportsTransportFailure(t *testing.T) {
	offline := errors.New("disconnected")
	transport := runtimeTransport{exec: func(conn.ExecRequest) (conn.ExecResult, error) {
		return conn.ExecResult{}, offline
	}}
	service := New(audit.NewRunner(conn.TransportFor(func(string) conn.Transport { return transport }), nil))
	if _, err := service.Runtimes(t.Context(), "bound"); !errors.Is(err, offline) {
		t.Fatalf("runtimes error = %v, want %v", err, offline)
	}
}

// TestPodmanServedWhenDockerProbeIsRefused is the path a person takes: the
// server runs Podman and `docker --version` is refused by policy. Listing
// and acting must go through podman; a refusal of the docker probe used to
// take the podman answer away and serve the server with docker ps.
func TestPodmanServedWhenDockerProbeIsRefused(t *testing.T) {
	refused := apperr.New(apperr.PanelPolicyDenied, "the host refused the docker command")
	var ran []string
	transport := runtimeTransport{exec: func(request conn.ExecRequest) (conn.ExecResult, error) {
		line := strings.Join(request.Argv, " ")
		ran = append(ran, line)
		switch {
		case slices.Equal(request.Argv, []string{"docker", "--version"}):
			return conn.ExecResult{}, refused
		case slices.Equal(request.Argv, []string{"podman", "--version"}):
			return conn.ExecResult{Stdout: []byte("podman version 4.9.3")}, nil
		case len(request.Argv) > 1 && request.Argv[0] == "podman" && request.Argv[1] == "ps":
			return conn.ExecResult{Stdout: read(t, "podman-ps.jsonl")}, nil
		case slices.Equal(request.Argv, []string{"podman", "restart", "web"}):
			return conn.ExecResult{}, nil
		}
		t.Fatalf("a podman server ran %q", line)
		return conn.ExecResult{}, nil
	}}
	service := New(audit.NewRunner(conn.TransportFor(func(string) conn.Transport { return transport }), nil))

	list, err := service.List(t.Context(), "bound")
	if err != nil {
		t.Fatalf("list on a podman server: %v", err)
	}
	if len(list) != 4 {
		t.Fatalf("listed %d containers, want podman's four", len(list))
	}
	if err := service.Act(t.Context(), "bound", "web", ActionRestart); err != nil {
		t.Fatalf("restart on a podman server: %v", err)
	}
	want := []string{
		"docker --version",
		"podman --version",
		"podman ps -a --no-trunc --format {{json .}}",
		"podman restart web",
	}
	if !slices.Equal(ran, want) {
		t.Fatalf("ran %q, want %q", ran, want)
	}
}

// TestBothProbesRefusedKeepTheirReasons: when neither version read answers,
// the call fails naming each cause and never guesses docker.
func TestBothProbesRefusedKeepTheirReasons(t *testing.T) {
	var ran []string
	transport := runtimeTransport{exec: func(request conn.ExecRequest) (conn.ExecResult, error) {
		line := strings.Join(request.Argv, " ")
		ran = append(ran, line)
		switch {
		case slices.Equal(request.Argv, []string{"docker", "--version"}):
			return conn.ExecResult{}, apperr.New(apperr.PanelPolicyDenied, "the host refused the docker command")
		case slices.Equal(request.Argv, []string{"podman", "--version"}):
			return conn.ExecResult{}, apperr.New(apperr.CmdTimeout, "podman did not answer in time")
		}
		t.Fatalf("no runtime was detected, yet the app ran %q", line)
		return conn.ExecResult{}, nil
	}}
	service := New(audit.NewRunner(conn.TransportFor(func(string) conn.Transport { return transport }), nil))

	_, err := service.List(t.Context(), "bound")
	if err == nil {
		t.Fatal("list without a detected runtime should fail instead of running docker ps")
	}
	var appErr *apperr.Error
	if !errors.As(err, &appErr) {
		t.Fatalf("error = %v, want an app error the panel can show", err)
	}
	if appErr.Code != apperr.PanelPolicyDenied {
		t.Errorf("code = %s, want %s", appErr.Code, apperr.PanelPolicyDenied)
	}
	for _, want := range []string{"docker: the host refused the docker command", "podman: podman did not answer in time"} {
		if !strings.Contains(appErr.Message, want) {
			t.Errorf("message %q does not name %q", appErr.Message, want)
		}
	}
	if want := []string{"docker --version", "podman --version"}; !slices.Equal(ran, want) {
		t.Fatalf("ran %q, want only the two probes %q", ran, want)
	}
}

func TestMissingDockerDaemonReportsDockerDown(t *testing.T) {
	res := audit.Result{Exit: 1, Stderr: []byte("failed to connect to the docker API at unix:///tmp/docker.sock; check if the path is correct and if the daemon is running: dial unix /tmp/docker.sock: connect: no such file or directory")}
	if err := checkExit(res); codeOf(err) != apperr.DockerDown {
		t.Fatalf("checkExit = %v, want %s", err, apperr.DockerDown)
	}
}

func TestPick(t *testing.T) {
	both := []Runtime{RuntimeDocker, RuntimePodman}
	if pick(both, "") != RuntimeDocker || pick(both, "podman") != RuntimePodman {
		t.Error("pick between both")
	}
	if pick([]Runtime{RuntimePodman}, "docker") != RuntimePodman {
		t.Error("a choice the server lacks falls back to what it has")
	}
	if pick(nil, "podman") != RuntimeDocker {
		t.Error("no runtime is docker, so errors say docker is missing")
	}
}

func TestPlansUseTheRuntime(t *testing.T) {
	p, err := planAction(RuntimePodman, "web", ActionRestart)
	if err != nil || p.Command != "podman restart web" || p.Sudo != "sudo podman restart web" {
		t.Errorf("plan = %+v, %v", p, err)
	}
	ip, err := planImage(RuntimePodman, "docker.io/library/nginx:alpine")
	if err != nil || ip.Command != "podman rmi docker.io/library/nginx:alpine" {
		t.Errorf("image plan = %+v, %v", ip, err)
	}
	vp, err := planVolume(RuntimePodman, "pmvol")
	if err != nil || vp.Command != "podman volume rm pmvol" {
		t.Errorf("volume plan = %+v, %v", vp, err)
	}
	if pl, err := pullCommand(RuntimePodman, "docker.io/library/nginx:alpine"); err != nil || pl != "podman pull docker.io/library/nginx:alpine" {
		t.Errorf("pull = %q, %v", pl, err)
	}
	rp, err := planRun(RuntimePodman, RunSpec{Name: "web", Image: "nginx:alpine", Restart: "always"})
	if err != nil || !strings.HasPrefix(rp.Command, "podman run -d --name web --restart always ") {
		t.Errorf("run = %+v, %v", rp, err)
	}
}

func TestHumanDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0:                    "Less than a second",
		time.Second:          "1 second",
		45 * time.Second:     "45 seconds",
		90 * time.Second:     "About a minute",
		10 * time.Minute:     "10 minutes",
		time.Hour:            "About an hour",
		5 * time.Hour:        "5 hours",
		72 * time.Hour:       "3 days",
		21 * 24 * time.Hour:  "3 weeks",
		90 * 24 * time.Hour:  "3 months",
		800 * 24 * time.Hour: "2 years",
	} {
		if got := humanDuration(d); got != want {
			t.Errorf("humanDuration(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestPodmanStatus(t *testing.T) {
	now := time.Unix(100_000, 0)
	for _, tc := range []struct {
		state           string
		code            int
		started, exited int64
		want            string
	}{
		{"running", 0, 100_000 - 3*3600, 0, "Up 3 hours"},
		{"paused", 0, 100_000 - 120, 0, "Up 2 minutes (Paused)"},
		{"exited", 137, 0, 100_000 - 30, "Exited (137) 30 seconds ago"},
		{"created", 0, 0, 0, "Created"},
		{"removing", 0, 0, 0, "Removing"},
	} {
		if got := podmanStatus(tc.state, tc.code, tc.started, tc.exited, now); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.state, got, tc.want)
		}
	}
}

func TestShapesReadBothForms(t *testing.T) {
	raw := func(s string) json.RawMessage { return json.RawMessage(s) }
	if textOrList(raw(`"a,b"`), ",") != "a,b" || textOrList(raw(`["a","b"]`), ",") != "a,b" || textOrList(raw(`null`), ",") != "" {
		t.Error("textOrList")
	}
	l := labelsOf(raw(`"com.docker.compose.project=web,com.docker.compose.project.config_files=a.yml,b.yml"`))
	if l["com.docker.compose.project"] != "web" || l["com.docker.compose.project.config_files"] != "a.yml" {
		t.Errorf("docker labels = %v", l)
	}
	if labelsOf(raw(`{"k":"v"}`))["k"] != "v" || len(labelsOf(raw(`null`))) != 0 {
		t.Error("podman labels")
	}
	if got := portsOf(raw(`[{"host_ip":"127.0.0.1","container_port":9000,"host_port":19000,"range":2,"protocol":"udp"}]`)); got != "127.0.0.1:19000-19001->9000-9001/udp" {
		t.Errorf("ports = %q", got)
	}
	if sizeOf(raw(`"69.9MB"`)) != 69_900_000 || sizeOf(raw(`1024`)) != 1024 {
		t.Error("sizeOf")
	}
	if n, ok := countOf(raw(`"N/A"`)); ok || n != 0 {
		t.Error("countOf N/A")
	}
	if _, ok := timeOf(raw(`"0001-01-01T00:00:00Z"`)); ok {
		t.Error("Podman's zero time is no time")
	}
}

func TestComposeCommandPodman(t *testing.T) {
	// podman-compose takes neither --project-directory nor a project
	// without its file, and writes the file relative to the folder.
	got, err := composeCommand(RuntimePodman, "stk", "/srv/stk", "compose.yml", "up")
	if err != nil || got != "cd /srv/stk && podman compose -p stk -f compose.yml up -d" {
		t.Errorf("up = %q, %v", got, err)
	}
	got, err = composeCommand(RuntimePodman, "stk", "/srv/stk", "", "down")
	if err != nil || got != "cd /srv/stk && podman compose -p stk down" {
		t.Errorf("down = %q, %v", got, err)
	}
	if _, err := composeCommand(RuntimePodman, "stk", "", "", "down"); err == nil {
		t.Error("Podman's compose needs the project's folder")
	}
	if _, err := composeCommand(RuntimePodman, "stk", "/srv/stk", "-o evil", "up"); err == nil {
		t.Error("a file that reads as an option went into the line")
	}
}

func TestParsePodmanVolumes(t *testing.T) {
	list, err := parsePodmanVolumes(read(t, "podman-volumes.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("volumes = %+v", list)
	}
	v := list[0]
	if v.Name != "pmvol" || v.Driver != "local" || v.Containers != 1 || v.Size != 0 || v.Created == "" || v.Mountpoint == "" {
		t.Errorf("pmvol = %+v", v)
	}
}

func TestParsePodmanStats(t *testing.T) {
	out := "abc123\t1.50%\t12.5MB / 2.08GB\t3\nnot a line\n\ndef456\t0.00%\t1.2kB / 512MB\t1\n"
	got := parsePodmanStats([]byte(out))
	if len(got) != 2 || got[0].ID != "abc123" || got[0].CPU != 1.5 || got[0].MemUsed != 12_500_000 || got[0].MemLimit != 2_080_000_000 || got[0].PIDs != 3 {
		t.Errorf("stats = %+v", got)
	}
}

func TestSpecFromPodmanInspect(t *testing.T) {
	ctr := read(t, "podman-inspect-ctr.json")
	img := `{"Env":["PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"],"Cmd":["/bin/sh"]}`
	spec, err := specFromInspect([]byte(string(ctr) + "\n" + recreateSep + "\n" + img))
	if err != nil {
		t.Fatal(err)
	}
	if spec.Name != "pm-vol" || spec.Restart != "unless-stopped" || spec.Network != "" {
		t.Errorf("spec = %+v", spec)
	}
	// Podman's own container=podman and HOME=/root are not the user's.
	if len(spec.Env) != 1 || spec.Env[0] != "FOO=bar" {
		t.Errorf("env = %v", spec.Env)
	}
	if len(spec.Ports) != 1 || spec.Ports[0].HostPort != 18080 || spec.Ports[0].ContainerPort != 80 {
		t.Errorf("ports = %+v", spec.Ports)
	}
}

// Bin is the CLI other apps reach into containers with: what the server
// has, and the one the user picked when it has both.
func TestBin(t *testing.T) {
	ctx := context.Background()
	s := New(&plainRunner{res: audit.Result{Stdout: []byte("version 27.3.1")}})
	got, err := s.Bin(ctx, "s1")
	if err != nil || got != "docker" {
		t.Errorf("both = %s, %v", got, err)
	}
	if err := s.UseRuntime("s1", "podman"); err != nil {
		t.Fatal(err)
	}
	if got, err = s.Bin(ctx, "s1"); err != nil || got != "podman" {
		t.Errorf("chosen = %s, %v", got, err)
	}
	transport := runtimeTransport{exec: func(request conn.ExecRequest) (conn.ExecResult, error) {
		if slices.Equal(request.Argv, []string{"podman", "--version"}) {
			return conn.ExecResult{Stdout: []byte("podman version 4.9.3")}, nil
		}
		return conn.ExecResult{Exit: 127}, nil
	}}
	only := New(audit.NewRunner(conn.TransportFor(func(string) conn.Transport { return transport }), nil))
	if got, err = only.Bin(ctx, "s1"); err != nil || got != "podman" {
		t.Errorf("podman only = %s, %v", got, err)
	}
	// An app that reaches into a container gets the probe's reason, not a
	// guessed docker.
	refused := New(audit.NewRunner(conn.TransportFor(func(string) conn.Transport {
		return runtimeTransport{exec: func(conn.ExecRequest) (conn.ExecResult, error) {
			return conn.ExecResult{}, apperr.New(apperr.PanelPolicyDenied, "the host refused the command")
		}}
	}), nil))
	if _, err := refused.Bin(ctx, "s1"); codeOf(err) != apperr.PanelPolicyDenied {
		t.Errorf("undetected = %v, want the probe's own reason", err)
	}
}
