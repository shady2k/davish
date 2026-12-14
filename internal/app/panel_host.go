package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	stdpath "path"
	"reflect"
	"strings"
	"sync"
	"time"

	"davish/internal/apperr"
	"davish/internal/audit"
	"davish/internal/cron"
	"davish/internal/database"
	"davish/internal/diag"
	"davish/internal/disk"
	"davish/internal/docker"
	"davish/internal/events"
	file "davish/internal/fs"
	davishgit "davish/internal/git"
	"davish/internal/localmon"
	"davish/internal/lock"
	"davish/internal/logs"
	"davish/internal/media"
	"davish/internal/nginx"
	"davish/internal/ollama"
	"davish/internal/packages"
	"davish/internal/platform"
	"davish/internal/ports"
	"davish/internal/security"
	"davish/internal/shellx"
	"davish/internal/sshkeys"
	"davish/internal/sudo"
	"davish/internal/svc"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"davish/internal/panel"
	"davish/internal/sysmon"
)

// PanelLaunch carries nocx's launch parameters for one selected applet.
type PanelLaunch struct {
	Host, Module, Origin, Theme, Socket, Token string
}

// ServePanel binds a web applet to nocx's authenticated launch connection.
func ServePanel(ctx context.Context, launch PanelLaunch, assets fs.FS, ready func(string) error) error {
	switch launch.Module {
	case "monitor", "services", "docker", "logs", "cron", "nginx", "keys", "packages", "git", "ports",
		"disk", "security", "database", "ollama", "deploy", "snippets", "widgets", "files":
	default:
		return errors.New("unknown Server Panel applet")
	}
	if !panel.ValidOrigin(launch.Origin) || strings.TrimSpace(launch.Host) == "" {
		return errors.New("panel requires a host label and one concrete embedding origin")
	}
	if launch.Theme == "" {
		launch.Theme = "dark"
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	bridge, err := panel.Dial(ctx, launch.Socket, launch.Token)
	if err != nil {
		return err
	}
	defer func() { _ = bridge.Close() }()
	go func() {
		<-bridge.Done()
		cancel()
	}()
	serverID := "panel"
	if panelHasMetrics(launch.Module) && bridge.HostKind() == "local" {
		serverID = sysmon.LocalID
	}
	host := &panelHost{bridge: bridge, serverID: serverID, module: launch.Module, log: slog.Default()}
	if launch.Module == "ollama" && bridge.HostKind() == "local" {
		host.useLocalOllama(ctx)
		defer host.ollama.Close()
	}
	if launch.Module == "files" {
		source := &panelMediaSource{ctx: ctx, bridge: bridge, id: serverID}
		host.media = media.New(source, &lock.Service{}, host.log)
	}
	page := panel.Page{
		Host: launch.Host, Module: launch.Module, ParentOrigin: launch.Origin, Theme: launch.Theme,
		HostKind: bridge.HostKind(), ServerID: serverID,
	}
	return panel.Serve(ctx, page, assets, http.HandlerFunc(host.serveRequest), ready)
}

type panelHost struct {
	bridge       *panel.Bridge
	serverID     string
	module       string
	log          *slog.Logger
	media        *media.Server
	ollama       *ollama.Service
	ollamaEvents panelEvents
}

func (h *panelHost) useLocalOllama(ctx context.Context) {
	h.ollamaEvents = make(chan panelEvent, 256)
	clients := &panelClients{ctx: ctx, bridge: h.bridge, id: h.serverID}
	auditLog := audit.New(panelDiscardEvents{})
	h.ollama = ollama.New(clients, panelOllamaDiscovery{clients: clients, log: auditLog},
		auditLog, h.ollamaEvents, ollama.Options{Dial: h.dialLocalOllama})
	h.ollama.UseRoot(panelRoot{bridge: h.bridge, serverID: h.serverID, optionalRead: true})
}

func panelHasMetrics(module string) bool {
	return module == "monitor" || module == "widgets"
}

func (h *panelHost) serveRequest(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, media.Prefix) {
		if h.media == nil {
			http.NotFound(w, r)
			return
		}
		h.media.ServeHTTP(w, r)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/api/bindings/")
	if name == "FilesUpload" && h.module == "files" {
		h.upload(w, r)
		return
	}
	if r.Header.Get("Content-Type") != "application/json" {
		http.Error(w, "unsupported panel request", http.StatusUnsupportedMediaType)
		return
	}
	var args []json.RawMessage
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20))
	if d.Decode(&args) != nil || args == nil || d.Decode(new(any)) != io.EOF {
		panelReply(w, http.StatusBadRequest, apperr.Format(apperr.New(apperr.InvalidInput, "invalid panel arguments")))
		return
	}
	switch {
	case name == "OllamaEvents" && h.ollama != nil && len(args) == 0:
		h.streamOllamaEvents(w, r)
		return
	case name == "MonitorWatch" && panelHasMetrics(h.module):
		if len(args) == 1 && string(args[0]) == `"`+h.serverID+`"` {
			h.watchMonitor(w, r)
			return
		}
	case name == "LogsFollow" && (h.module == "logs" || h.module == "services" || h.module == "docker"):
		h.followLogs(w, r, args)
		return
	}
	value, err := h.call(r.Context(), name, args)
	if err != nil {
		panelReply(w, http.StatusBadGateway, panelError(err))
		return
	}
	panelReply(w, http.StatusOK, value)
}

func panelReply(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// panelClients lives for one binding call. In particular a command's
// structured refusal survives the audit runner's conversion to SSH status.
type panelClients struct {
	ctx     context.Context
	bridge  *panel.Bridge
	id      string
	monitor bool
	close   []io.Closer
	mu      sync.Mutex
	refusal panel.Failure
}

func (c *panelClients) Client(id string) (*ssh.Client, error) {
	if id != c.id {
		return nil, apperr.New(apperr.InvalidInput, "panel is bound to one host")
	}
	connect := c.bridge.SSH
	if c.monitor {
		connect = c.bridge.MonitorSSH
	}
	client, err := connect(c.ctx, func(err error) {
		// Closing a local SSH session is also how audit stops a timed-out
		// command. Keep the audit result unless nocx sent a refusal.
		var failure panel.Failure
		if !errors.As(err, &failure) {
			return
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.refusal == "" {
			c.refusal = failure
		}
	})
	if err == nil {
		c.mu.Lock()
		c.close = append(c.close, client)
		c.mu.Unlock()
	}
	return client, err
}

func (c *panelClients) SFTP(id string) (*sftp.Client, error) {
	if id != c.id {
		return nil, apperr.New(apperr.InvalidInput, "panel is bound to one host")
	}
	client, err := c.bridge.SFTP(c.ctx)
	if err == nil {
		c.mu.Lock()
		c.close = append(c.close, client)
		c.mu.Unlock()
	}
	return client, err
}

func (c *panelClients) LoginKeys(_ context.Context, id string) ([]string, error) {
	if id != c.id {
		return nil, apperr.New(apperr.InvalidInput, "panel is bound to one host")
	}
	// The launcher keeps the login credential. No local keyring or SSH
	// agent is opened to reconstruct it.
	return nil, nil
}

func (c *panelClients) WaitPlatform(_ context.Context, _ string) platform.OS {
	// The launcher's remote metric collector is Linux. This source is
	// never handed to the local Monitor.
	return platform.Linux
}

func (c *panelClients) release() {
	c.mu.Lock()
	conns := c.close
	c.close = nil
	c.mu.Unlock()
	for _, conn := range conns {
		_ = conn.Close()
	}
}

type panelOllamaDiscovery struct {
	clients *panelClients
	log     *audit.Log
}

func (p panelOllamaDiscovery) RunInput(ctx context.Context, id, app, line string, stdin []byte) (audit.Result, error) {
	clients := &panelClients{ctx: ctx, bridge: p.clients.bridge, id: p.clients.id}
	defer clients.release()
	result, err := audit.NewRunner(clients, p.log).RunInput(ctx, id, app, line, stdin)
	clients.mu.Lock()
	defer clients.mu.Unlock()
	if clients.refusal != "" {
		return audit.Result{}, clients.refusal
	}
	return result, err
}

func (h *panelHost) dialLocalOllama(ctx context.Context, serverID, addr string) (net.Conn, error) {
	if serverID != h.serverID {
		return nil, apperr.New(apperr.InvalidInput, "panel is bound to one host")
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if host == "localhost" {
		host = "127.0.0.1"
	}
	if !net.ParseIP(host).IsLoopback() {
		return nil, apperr.New(apperr.PlatformUnsupported, "The Server Panel connects to Ollama on local loopback addresses.")
	}
	return (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(host, port))
}

func (h *panelHost) streamOllamaEvents(w http.ResponseWriter, r *http.Request) {
	send, err := panelStream(w)
	if err != nil {
		return
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case event := <-h.ollamaEvents:
			if send(event.Name, event.Value) != nil {
				return
			}
		}
	}
}

// panelRoot leaves authorization and credentials with the coordinator.
type panelRoot struct {
	bridge       *panel.Bridge
	serverID     string
	optionalRead bool
}

func (r panelRoot) Run(ctx context.Context, serverID, _ string, line string, stdin []byte) (audit.Result, error) {
	if _, err := r.State(ctx, serverID); err != nil {
		return audit.Result{}, err
	}
	result, err := r.bridge.RunRoot(ctx, line, stdin)
	if r.optionalRead {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		var unavailable panel.Failure
		if errors.As(err, &unavailable) && (unavailable == "policy_denied" || unavailable == "cancelled") {
			// The ordinary view can still render with the data it could read.
			return result, apperr.New(apperr.CmdNeedsRoot, "the privileged read was declined")
		}
	}
	return result, err
}

func (r panelRoot) State(ctx context.Context, serverID string) (string, error) {
	if serverID != r.serverID {
		return "", apperr.New(apperr.InvalidInput, "panel is bound to one host")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	select {
	case <-r.bridge.Done():
		return "", panel.Failure("disconnected")
	default:
		// The applet can submit a request without collecting a password.
		// The coordinator and host still decide each invocation.
		return sudo.Ready, nil
	}
}

func (r panelRoot) Prepare(context.Context, string, string, string) (string, []byte, error) {
	return "", nil, apperr.New(apperr.CmdNeedsRoot, "database backup and restore require split privileges")
}

func (h *panelHost) call(ctx context.Context, name string, args []json.RawMessage) (any, error) {
	clients := &panelClients{ctx: ctx, bridge: h.bridge, id: h.serverID, monitor: h.module == "monitor"}
	defer clients.release()
	run := audit.NewRunner(clients, audit.New(panelDiscardEvents{}))
	a := &App{ctx: ctx, lock: &lock.Service{}}
	root := panelRoot{bridge: h.bridge, serverID: h.serverID}
	switch name {
	case "CronList", "SecurityReport", "ServicesJournal", "DiskOverview", "DiskCleanups", "DiskPreview":
		root.optionalRead = true
	}
	bindings := map[string]any{}
	switch h.module {
	case "services":
		a.services = svc.New(run)
		a.services.UseRoot(root)
		bindings = map[string]any{
			"ServicesList": a.ServicesList, "ServicesStatus": a.ServicesStatus,
			"ServicesJournal": a.ServicesJournal, "ServicesPlan": a.ServicesPlan,
			"ServicesAct": a.ServicesAct, "ServicesPlanRemove": a.ServicesPlanRemove,
			"ServicesRemove": a.ServicesRemove,
		}
	case "docker":
		a.docker = docker.New(run)
		a.docker.UseRoot(root)
		a.docker.UseConns(clients)
		bindings = map[string]any{
			"DockerList": a.DockerList, "DockerStats": a.DockerStats, "DockerInspect": a.DockerInspect,
			"DockerLogs": a.DockerLogs, "DockerDiskUse": a.DockerDiskUse, "DockerStackIcon": a.DockerStackIcon,
			"DockerPlan": a.DockerPlan, "DockerAct": a.DockerAct, "DockerImages": a.DockerImages,
			"DockerImage": a.DockerImage, "DockerPlanImage": a.DockerPlanImage, "DockerRemoveImage": a.DockerRemoveImage,
			"DockerVolumes": a.DockerVolumes, "DockerPlanVolume": a.DockerPlanVolume, "DockerRemoveVolume": a.DockerRemoveVolume,
			"DockerPullCommand": a.DockerPullCommand, "DockerPlanRun": a.DockerPlanRun, "DockerComposeCommand": a.DockerComposeCommand,
			"DockerPlanStack": a.DockerPlanStack, "DockerCreateStack": a.DockerCreateStack, "DockerCreate": a.DockerCreate,
			"DockerRunCommand": a.DockerRunCommand, "DockerRuntimes": a.DockerRuntimes,
		}
	case "logs":
		a.logSearch = logs.NewSearcher(run)
		bindings = map[string]any{"LogsSearch": a.LogsSearch, "LogsAround": a.LogsAround}
	case "widgets":
		a.services = svc.New(run)
		a.docker = docker.New(run)
		a.docker.UseConns(clients)
		bindings = map[string]any{"ServicesList": a.ServicesList, "DockerList": a.DockerList}
	case "monitor":
		if h.serverID == sysmon.LocalID {
			return nil, apperr.New(apperr.PlatformUnsupported, "This view is unavailable for the local host")
		}
		a.sysmon = sysmon.New(clients, panelDiscardEvents{}, h.log, sysmon.Options{})
		bindings = map[string]any{
			"MonitorProcesses": a.MonitorProcesses, "MonitorGPUProcesses": a.MonitorGPUProcesses,
			"MonitorSystemInfo": a.MonitorSystemInfo,
		}
	case "cron":
		a.cron = cron.New(run, clients)
		a.cron.UseRoot(root)
		bindings = map[string]any{
			"CronList": a.CronList, "CronPlan": a.CronPlan,
			"CronApply": a.CronApply, "CronRuns": a.CronRuns,
			"CronPreview": a.CronPreview,
		}
	case "nginx":
		a.nginx = nginx.New(run, clients, panelDiscardEvents{})
		a.nginx.UseRoot(root)
		engine := docker.New(run)
		engine.UseRoot(root)
		a.nginx.UseEngine(engine)
		bindings = map[string]any{
			"NginxList": a.NginxList, "NginxPlanToggle": a.NginxPlanToggle,
			"NginxToggle": a.NginxToggle, "NginxTest": a.NginxTest,
			"NginxReloadCommand": a.NginxReloadCommand, "NginxReload": a.NginxReload,
			"NginxCheckCerts": a.NginxCheckCerts, "NginxPlanRemove": a.NginxPlanRemove,
			"NginxRemove": a.NginxRemove, "NginxSiteOptions": a.NginxSiteOptions,
			"NginxRenderSite": a.NginxRenderSite, "NginxPlanCreate": a.NginxPlanCreate,
			"NginxCreate": a.NginxCreate, "NginxPlanEdit": a.NginxPlanEdit,
			"NginxEdit": a.NginxEdit, "NginxContainerList": a.NginxContainerList,
			"NginxContainerFile": a.NginxContainerFile, "NginxContainerTest": a.NginxContainerTest,
			"NginxContainerReload": a.NginxContainerReload,
		}
	case "keys":
		a.keys = sshkeys.New(clients, run)
		bindings = map[string]any{
			"KeysAuthorized": a.KeysAuthorized, "KeysPlanAdd": a.KeysPlanAdd,
			"KeysAdd": a.KeysAdd, "KeysPlanRemove": a.KeysPlanRemove,
			"KeysRemove": a.KeysRemove, "KeysServer": a.KeysServer,
			"KeysPlanCreate": a.KeysPlanCreate, "KeysCreate": a.KeysCreate,
			"KeysPlanGitTest": a.KeysPlanGitTest, "KeysGitTest": a.KeysGitTest,
		}
	case "packages":
		a.packages = packages.New(run, panelDiscardEvents{})
		bindings = map[string]any{
			"PackagesInventory": a.PackagesInventory, "PackagesApps": a.PackagesApps,
			"PackagesNpmGlobals": a.PackagesNpmGlobals, "PackagesPlan": a.PackagesPlan,
			"PackagesCheckSecurity": a.PackagesCheckSecurity, "PackagesSetup": a.PackagesSetup,
		}
	case "git":
		a.git = davishgit.New(run)
		bindings = map[string]any{
			"GitFind": a.GitFind, "GitStatus": a.GitStatus,
			"GitLog": a.GitLog, "GitDiff": a.GitDiff,
			"GitBranches": a.GitBranches, "GitPlan": a.GitPlan,
			"GitRun": a.GitRun, "GitPlanClone": a.GitPlanClone,
			"GitInitCommand": a.GitInitCommand, "GitRemoteCommand": a.GitRemoteCommand,
			"GitDeployInfo": a.GitDeployInfo, "GitDeployLine": a.GitDeployLine,
			"GitIdentity": a.GitIdentity, "GitClone": a.GitClone,
			"GitHostLogin": a.GitHostLogin,
		}
	case "ports":
		a.ports = ports.NewLister(run)
		bindings = map[string]any{
			"PortsList": a.PortsList, "PortsProbe": a.PortsProbe,
		}
	case "disk":
		a.files = file.New(clients, run, h.log)
		a.files.UseRoot(root)
		a.disk = disk.New(run, a.files)
		a.disk.UseRoot(root)
		bindings = map[string]any{
			"DiskMounts": a.DiskMounts, "DiskUsage": a.DiskUsage,
			"DiskOverview": a.DiskOverview, "DiskCleanups": a.DiskCleanups,
			"DiskTruncate": a.DiskTruncate, "DiskPreview": a.DiskPreview,
		}
	case "security":
		a.security = security.New(run)
		a.security.UseRoot(root)
		bindings = map[string]any{
			"SecurityReport": a.SecurityReport, "SecurityPlan": a.SecurityPlan,
			"SecurityApply": a.SecurityApply, "SecurityPasswordPlan": a.SecurityPasswordPlan,
		}
	case "ollama":
		if h.ollama != nil {
			a.ollama = h.ollama
			bindings = map[string]any{
				"OllamaFind": a.OllamaFind, "OllamaVersion": a.OllamaVersion,
				"OllamaModels": a.OllamaModels, "OllamaPullLine": a.OllamaPullLine,
				"OllamaPull": a.OllamaPull, "OllamaPulls": a.OllamaPulls,
				"OllamaCancelPull": a.OllamaCancelPull, "OllamaDeleteLine": a.OllamaDeleteLine,
				"OllamaDelete": a.OllamaDelete, "OllamaChat": a.OllamaChat,
				"OllamaStopChat": a.OllamaStopChat,
			}
		}
	case "database":
		a.databases = database.New(run)
		a.databases.UseRoot(root)
		bindings = map[string]any{
			"DatabaseList": a.DatabaseList, "DatabaseCreateSQL": a.DatabaseCreateSQL,
			"DatabaseCreate": a.DatabaseCreate, "DatabaseDropSQL": a.DatabaseDropSQL,
			"DatabaseDrop": a.DatabaseDrop, "DatabaseDump": a.DatabaseDump,
			"DatabaseDumps": a.DatabaseDumps, "DatabaseRestoreCommand": a.DatabaseRestoreCommand,
			"DatabaseRestore": a.DatabaseRestore, "DatabaseFind": a.DatabaseFind,
			"DatabaseSQLite": a.DatabaseSQLite, "DatabaseSQLiteBackup": a.DatabaseSQLiteBackup,
			"DatabaseSQLiteRestoreLine": a.DatabaseSQLiteRestoreLine, "DatabaseSQLiteRows": a.DatabaseSQLiteRows,
		}
	case "deploy":
		a.git = davishgit.New(run)
		bindings = map[string]any{
			"DeployPlan": a.DeployPlan, "GitFind": a.GitFind,
			"GitDeployInfo": a.GitDeployInfo, "GitDeployLine": a.GitDeployLine,
			"GitStatus": a.GitStatus,
		}
	case "files":
		bindings = h.fileBindings(ctx)
		a.files = file.New(clients, run, h.log)
		a.files.UseRoot(root)
		bindings["FilesPlanListAsRoot"], bindings["FilesListAsRoot"] = a.FilesPlanListAsRoot, a.FilesListAsRoot
		bindings["FilesPlanReadAsRoot"], bindings["FilesReadAsRoot"] = a.FilesPlanReadAsRoot, a.FilesReadAsRoot
		bindings["FilesPlanSaveAsRoot"], bindings["FilesSaveAsRoot"] = a.FilesPlanSaveAsRoot, a.FilesSaveAsRoot
		a.diag = diag.New(run, clients)
		bindings["DiagRun"] = a.DiagRun
		if h.media != nil {
			bindings["MediaURL"] = func(id, name string) (string, error) {
				if id != h.serverID {
					return "", apperr.New(apperr.InvalidInput, "panel is bound to one host")
				}
				url, err := h.media.URL(id, name)
				if err != nil {
					return "", err
				}
				return "." + url[:strings.LastIndexByte(url, '/')] + "/content", nil
			}
			bindings["MediaRelease"] = func(relative string) {
				h.media.Release(strings.TrimPrefix(relative, "."))
			}
		}
	}
	if (h.module == "services" || h.module == "docker") && (name == "LogsSearch" || name == "LogsAround") {
		a.logSearch = logs.NewSearcher(run)
		bindings["LogsSearch"], bindings["LogsAround"] = a.LogsSearch, a.LogsAround
	}
	fn := bindings[name]
	if fn == nil {
		return nil, apperr.New(apperr.PlatformUnsupported, "This action is unavailable in the embedded panel")
	}
	result, err := bindHostMethod(fn, args)
	clients.mu.Lock()
	defer clients.mu.Unlock()
	if clients.refusal != "" {
		return nil, clients.refusal
	}
	return result, err
}

type panelDiscardEvents struct{}

func (panelDiscardEvents) Emit(string, any) {}

func bindHostMethod(fn any, raw []json.RawMessage) (any, error) {
	binding := reflect.ValueOf(fn)
	t := binding.Type()
	if len(raw) != t.NumIn() {
		return nil, apperr.New(apperr.InvalidInput, "incorrect number of panel arguments")
	}
	args := make([]reflect.Value, len(raw))
	for index, value := range raw {
		arg := reflect.New(t.In(index))
		if string(value) == "null" || json.Unmarshal(value, arg.Interface()) != nil {
			return nil, apperr.New(apperr.InvalidInput, "invalid panel argument")
		}
		args[index] = arg.Elem()
	}
	result := binding.Call(args)
	if len(result) > 0 && t.Out(len(result)-1) == reflect.TypeFor[error]() {
		if err, _ := result[len(result)-1].Interface().(error); err != nil {
			return nil, err
		}
		result = result[:len(result)-1]
	}
	if len(result) == 1 {
		return result[0].Interface(), nil
	}
	return nil, nil
}

func (h *panelHost) fileBindings(ctx context.Context) map[string]any {
	b := h.bridge
	check := func(id string) error {
		if id != h.serverID {
			return apperr.New(apperr.InvalidInput, "panel is bound to one host")
		}
		return nil
	}
	return map[string]any{
		"FilesHome": func(id string) (string, error) {
			if err := check(id); err != nil {
				return "", err
			}
			return b.FilesHome(ctx)
		},
		"FilesList": func(id, name string) ([]file.Entry, error) {
			if err := check(id); err != nil {
				return nil, err
			}
			items, err := b.FilesList(ctx, name)
			entries := make([]file.Entry, 0, len(items))
			for _, item := range items {
				entry := panelFileEntry(item.FileMetadata)
				entry.Target = item.LinkTarget
				entry.Dir = entry.Dir || item.TargetIsDir
				entries = append(entries, entry)
			}
			return entries, err
		},
		"FilesStat": func(id, name string) (file.Entry, error) {
			if err := check(id); err != nil {
				return file.Entry{}, err
			}
			item, err := b.FilesStat(ctx, name)
			return panelFileEntry(item), err
		},
		"FilesRead": func(id, name string) (any, error) {
			if err := check(id); err != nil {
				return nil, err
			}
			value, err := b.FilesRead(ctx, name)
			return struct {
				file.File
				Version string `json:"version"`
			}{file.File{Entry: panelFileEntry(value.File), Data: value.Data}, value.Version}, err
		},
		"FilesSave": func(id, name string, data []byte, opts struct {
			Version string `json:"version"`
			Backup  bool   `json:"backup"`
		},
		) (any, error) {
			if err := check(id); err != nil {
				return nil, err
			}
			value, err := b.FilesSave(ctx, name, data, opts.Version, opts.Backup)
			return struct {
				file.SaveResult
				Version string `json:"version"`
			}{file.SaveResult{Entry: panelFileEntry(value.File), Backup: value.Backup}, value.Version}, err
		},
		"FilesMkdir": func(id, name string) error {
			if err := check(id); err != nil {
				return err
			}
			return b.FilesMkdir(ctx, name)
		},
		"FilesCreate": func(id, name string) error {
			if err := check(id); err != nil {
				return err
			}
			return b.FilesCreate(ctx, name)
		},
		"FilesRename": func(id, from, to string) error {
			if err := check(id); err != nil {
				return err
			}
			return b.FilesRename(ctx, from, to)
		},
		"FilesSearch": func(id string, query file.SearchQuery, _ string) (file.SearchResult, error) {
			if err := check(id); err != nil {
				return file.SearchResult{}, err
			}
			result, err := b.FilesSearch(ctx, panel.FileSearchQuery(query))
			hits := make([]file.SearchHit, 0, len(result.Hits))
			for _, hit := range result.Hits {
				hits = append(hits, file.SearchHit(hit))
			}
			return file.SearchResult{Hits: hits, Truncated: result.Truncated, Denied: result.Denied, TimedOut: result.TimedOut}, err
		},
		"FilesPlanRemove": func(id, name string) (any, error) {
			if err := check(id); err != nil {
				return nil, err
			}
			plan, err := b.FilesPlanRemove(ctx, name)
			if err != nil {
				return nil, err
			}
			entry := panelFileEntry(plan.File)
			command := shellx.Cmd("rm", "--", name)
			if entry.Dir {
				command = shellx.Cmd("rmdir", "--", name)
				if plan.NonEmpty {
					command = shellx.Cmd("rm", "-r", "--", name)
				}
			}
			return struct {
				file.RemovePlan
				Version string `json:"version"`
			}{file.RemovePlan{Entry: entry, NonEmpty: plan.NonEmpty, Command: command.String()}, plan.Version}, nil
		},
		"FilesRemove": func(id, name, version string) error {
			if err := check(id); err != nil {
				return err
			}
			err := b.FilesRemove(ctx, name, version)
			switch {
			case errors.Is(err, panel.Failure("version_conflict")):
				return apperr.New(apperr.FSStale, "path changed since the delete was confirmed")
			case errors.Is(err, panel.Failure("permission_denied")):
				// DeleteDialog reserves the generic permission code for plans
				// with a sudo fallback. Panel removals have no such fallback.
				return panel.Failure("delete_permission_denied")
			default:
				return err
			}
		},
		"FilesAccess": func(id, name string) (file.Access, error) {
			if err := check(id); err != nil {
				return file.Access{}, err
			}
			ok, err := b.FilesAccess(ctx, name)
			return file.Access{Writable: ok}, err
		},
		"FilesDownload": func(id, name string) (string, error) {
			if err := check(id); err != nil {
				return "", err
			}
			return b.FilesDownload(ctx, name)
		},
	}
}

func panelFileEntry(meta panel.FileMetadata) file.Entry {
	kind := file.KindOther
	mode := fs.FileMode(meta.Mode & 0o777)
	switch meta.Mode & 0o170000 {
	case 0o040000:
		kind, mode = file.KindDir, mode|fs.ModeDir
	case 0o100000:
		kind = file.KindFile
	case 0o120000:
		kind, mode = file.KindLink, mode|fs.ModeSymlink
	}
	return file.Entry{
		Name: stdpath.Base(meta.Path), Path: meta.Path, Kind: kind, Dir: kind == file.KindDir,
		Size: meta.Size, Mode: mode.String(), Perm: meta.Mode & 0o7777,
		ModTime: meta.ModTime, UID: meta.UID, GID: meta.GID,
	}
}

type panelEvent struct {
	Name  string `json:"event"`
	Value any    `json:"value"`
}

type panelEvents chan panelEvent

func (events panelEvents) Emit(name string, value any) {
	select {
	case events <- panelEvent{name, value}:
	default:
	}
}

func panelStream(w http.ResponseWriter) (func(string, any) error, error) {
	w.Header().Set("Content-Type", "application/x-ndjson")
	response := http.NewResponseController(w)
	if err := response.Flush(); err != nil {
		return nil, err
	}
	return func(name string, value any) error {
		if err := response.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
			return err
		}
		if err := json.NewEncoder(w).Encode(panelEvent{name, value}); err != nil {
			return err
		}
		if err := response.Flush(); err != nil {
			return err
		}
		return response.SetWriteDeadline(time.Time{})
	}, nil
}

func (h *panelHost) watchMonitor(w http.ResponseWriter, r *http.Request) {
	send, err := panelStream(w)
	if err != nil {
		return
	}
	if h.serverID == sysmon.LocalID {
		ticks := make(panelEvents, 8)
		local := sysmon.New(nil, ticks, h.log, sysmon.Options{Local: localmon.New()})
		local.Watch(sysmon.LocalID) //nolint:contextcheck // Watch has no context input; Close follows the HTTP request.
		defer local.Close()
		for {
			select {
			case <-r.Context().Done():
				return
			case event := <-ticks:
				if send(event.Name, event.Value) != nil {
					return
				}
			}
		}
	}
	err = consumePanelStream(r.Context(), h.bridge.FollowMonitor, func(stream io.Reader) error {
		decoder := sysmon.NewReader(stream)
		var previous *sysmon.Snapshot
		for {
			value, err := decoder.Next()
			if errors.Is(err, sysmon.ErrMalformed) {
				continue
			}
			if err != nil {
				return err
			}
			if previous != nil {
				if err := send(events.SysmonTick, sysmon.Rate(h.serverID, *previous, value)); err != nil {
					return err
				}
			}
			previous = &value
		}
	})
	if r.Context().Err() == nil {
		state := sysmon.StateError
		if errors.Is(err, panel.Failure("unsupported_operation")) {
			state = sysmon.StateUnsupported
		}
		status := struct {
			sysmon.Status
			Failure any `json:"failure,omitempty"`
		}{Status: sysmon.Status{
			ServerID: h.serverID, State: state, OS: platform.Linux, Message: "Remote metrics stream ended",
		}}
		if err != nil {
			status.Failure = panelError(err)
		}
		_ = send(events.SysmonStatus, status)
	}
}

func (h *panelHost) followLogs(w http.ResponseWriter, r *http.Request, args []json.RawMessage) {
	var id string
	var input struct {
		ServerID string `json:"serverID"`
		Kind     string `json:"kind"`
		Target   string `json:"target"`
		AsRoot   bool   `json:"asRoot"`
	}
	if len(args) != 2 || json.Unmarshal(args[0], &id) != nil || len(id) != 36 ||
		json.Unmarshal(args[1], &input) != nil || input.ServerID != h.serverID {
		panelReply(w, http.StatusBadRequest, apperr.Format(apperr.New(apperr.InvalidInput, "invalid panel log source")))
		return
	}
	send, err := panelStream(w)
	if err != nil {
		return
	}
	err = consumePanelStream(r.Context(), func(ctx context.Context, emit func([]byte) error) error {
		return h.bridge.FollowLogs(ctx, input.Kind, input.Target, input.AsRoot, emit)
	}, func(stream io.Reader) error {
		scanner := bufio.NewScanner(stream)
		scanner.Buffer(make([]byte, 4096), 1<<20)
		for scanner.Scan() {
			if err := send(events.LogsLine, logs.Lines{StreamID: id, Lines: []string{scanner.Text()}}); err != nil {
				return err
			}
		}
		return scanner.Err()
	})
	if r.Context().Err() == nil {
		var failure any
		if err != nil {
			failure = panelError(err)
		}
		_ = send(events.LogsEnd, map[string]any{"streamID": id, "error": failure})
	}
}

func panelError(err error) any {
	var failure panel.Failure
	if errors.As(err, &failure) {
		return map[string]any{"code": failure, "message": string(failure)}
	}
	return apperr.Format(err)
}

func consumePanelStream(ctx context.Context, follow func(context.Context, func([]byte) error) error, read func(io.Reader) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := follow(ctx, func(data []byte) error {
			_, err := pw.Write(data)
			return err
		})
		_ = pw.CloseWithError(err)
		done <- err
	}()
	err := read(pr)
	cancel()
	_ = pr.Close()
	producer := <-done
	if err == nil || errors.Is(err, io.EOF) {
		return producer
	}
	return err
}

func (h *panelHost) upload(w http.ResponseWriter, r *http.Request) {
	name, err := url.PathUnescape(r.Header.Get("X-Panel-Path"))
	if err != nil || r.Header.Get("Content-Type") != "application/octet-stream" ||
		r.Header.Get("X-Panel-Host") != h.serverID || r.ContentLength < 0 {
		panelReply(w, http.StatusBadRequest, apperr.Format(apperr.New(apperr.InvalidInput, "invalid panel upload")))
		return
	}
	err = h.bridge.FilesUpload(r.Context(), name, r.ContentLength, r.Body, nil)
	if err != nil {
		panelReply(w, http.StatusBadGateway, panelError(err))
		return
	}
	panelReply(w, http.StatusOK, nil)
}

// The media service reuses one read-only client until the frame closes.
type panelMediaSource struct {
	ctx    context.Context
	bridge *panel.Bridge
	id     string
	mu     sync.Mutex
	client *sftp.Client
}

func (s *panelMediaSource) SFTP(id string) (*sftp.Client, error) {
	if id != s.id {
		return nil, apperr.New(apperr.InvalidInput, "panel is bound to one host")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client != nil {
		return s.client, nil
	}
	client, err := s.bridge.SFTP(s.ctx)
	if err == nil {
		s.client = client
	}
	return client, err
}
