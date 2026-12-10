package app

import (
	"context"
	"log/slog"

	"davish/internal/audit"
	"davish/internal/conn"
	"davish/internal/cron"
	"davish/internal/database"
	"davish/internal/diag"
	"davish/internal/disk"
	"davish/internal/docker"
	"davish/internal/fs"
	"davish/internal/git"
	"davish/internal/lock"
	"davish/internal/logs"
	"davish/internal/media"
	"davish/internal/nginx"
	"davish/internal/ollama"
	"davish/internal/packages"
	"davish/internal/ports"
	"davish/internal/security"
	"davish/internal/shortcut"
	"davish/internal/sshkeys"
	"davish/internal/svc"
	"davish/internal/sysmon"
)

type hostApps struct {
	keys      *sshkeys.Service
	ollama    *ollama.Service
	files     *fs.Service
	shortcuts *shortcut.Service
	services  *svc.Service
	docker    *docker.Service
	logSearch *logs.Searcher
	cron      *cron.Service
	nginx     *nginx.Service
	packages  *packages.Service
	git       *git.Service
	databases *database.Service
	ports     *ports.Lister
	disk      *disk.Service
	security  *security.Service
	diag      *diag.Service
}

type hostEvents interface {
	Emit(string, any)
}

func newHostApps(source conn.TransportSource, runner *audit.Runner, journal *audit.Log, emit hostEvents, log *slog.Logger, login sshkeys.LoginKeys) *hostApps {
	files := fs.New(source, runner, log)
	engine := docker.New(runner)
	engine.UseConns(source)
	web := nginx.New(runner, source, emit)
	web.UseEngine(engine)
	return &hostApps{
		keys:      sshkeys.New(source, runner, login),
		files:     files,
		services:  svc.New(runner),
		docker:    engine,
		cron:      cron.New(runner, source),
		nginx:     web,
		packages:  packages.New(runner, emit),
		git:       git.New(runner),
		shortcuts: shortcut.New(files, journal),
		databases: database.New(runner),
		ports:     ports.NewLister(runner),
		disk:      disk.New(runner, files),
		security:  security.New(runner),
		diag:      diag.New(runner, source),
		logSearch: logs.NewSearcher(runner),
	}
}

// PanelBindings supplies request-scoped receivers sharing the host services.
// The launcher owns the selected connection, authorization and audit journal.
func PanelBindings(ctx context.Context, source conn.TransportSource, localOllama bool, monitor *sysmon.Service, media *media.Server) func(context.Context) *App {
	runner := audit.NewRunner(source, nil)
	emit := discardHostEvents{}
	apps := newHostApps(source, runner, nil, emit, slog.Default(), nil)
	if localOllama {
		apps.ollama = ollama.NewPanel(runner, emit)
		context.AfterFunc(ctx, apps.ollama.Close)
	}
	unlocked := &lock.Service{}
	return func(ctx context.Context) *App {
		return &App{ctx: audit.WithLauncherDeadline(ctx), hostApps: apps, lock: unlocked, sysmon: monitor, media: media}
	}
}

type discardHostEvents struct{}

func (discardHostEvents) Emit(string, any) {}
