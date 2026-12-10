package panel

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"

	"davish/internal/app"
	"davish/internal/apperr"
	"davish/internal/conn"
)

// The names are the same bindings used by the desktop applets. The
// allowlist is scoped to the selected applet and never includes shell,
// connection management, native dialogs or credential handling.
var hostBindings = map[string]string{
	"monitor": `MonitorProcesses@ MonitorGPUProcesses@ MonitorSystemInfo@`,
	"keys": `KeysAuthorized@ KeysPlanAdd@ KeysAdd@ KeysPlanRemove@ KeysRemove@
		KeysServer@ KeysPlanCreate@ KeysCreate@ KeysPlanGitTest@ KeysGitTest@`,
	"ollama": `OllamaFind@ OllamaVersion@ OllamaModels@ OllamaPullLine OllamaPull@
		OllamaPulls@ OllamaCancelPull OllamaDeleteLine OllamaDelete@ OllamaChat@ OllamaStopChat`,
	"services": `ServicesList@ ServicesStatus@ ServicesJournal@ ServicesPlan
		ServicesAct@ ServicesPlanRemove@ ServicesRemove@`,
	"docker": `DockerList@ DockerStats@ DockerInspect@ DockerLogs@ DockerDiskUse@
		DockerStackIcon@ DockerPlan@ DockerAct@ DockerImages@ DockerImage@
		DockerPlanImage@ DockerRemoveImage@ DockerVolumes@ DockerPlanVolume@
		DockerRemoveVolume@ DockerPullCommand@ DockerPlanRun@ DockerComposeCommand@
		DockerPlanStack DockerCreateStack@ DockerCreate@ DockerRunCommand@
		DockerRuntimes@ DockerUseRuntime@`,
	"cron": `CronList@ CronPlan@ CronApply@ CronRuns@ CronPreview`,
	"nginx": `NginxList@ NginxPlanToggle@ NginxToggle@ NginxTest@ NginxReloadCommand
		NginxReload@ NginxCheckCerts@ NginxPlanRemove@ NginxRemove@ NginxSiteOptions@
		NginxRenderSite NginxPlanCreate@ NginxCreate@ NginxPlanSSL@ NginxPlanEdit@
		NginxEdit@ NginxContainerList@ NginxContainerFile@ NginxContainerTest@ NginxContainerReload@`,
	"packages": `PackagesInventory@ PackagesApps@ PackagesNpmGlobals@
		PackagesPlan PackagesCheckSecurity@ PackagesSetup@`,
	"git": `GitFind@ GitStatus@ GitLog@ GitDiff@ GitBranches@ GitPlan@ GitRun@
		GitPlanClone GitInitCommand GitRemoteCommand GitDeployInfo@ GitDeployLine
		GitIdentity@ GitClone@ GitHostLogin@`,
	"ports": `PortsList@ PortsProbe@`,
	"disk": `DiskMounts@ DiskUsage@ DiskOverview@ DiskCancel DiskCleanups@
		DiskClean@ DiskPlanRemove@ DiskRemove@ DiskPlanTruncate DiskTruncate@ DiskPreview@`,
	"security": `SecurityReport@ SecurityPlan SecurityApply@ SecurityPasswordPlan`,
	"database": `DatabaseList@ DatabaseCreateSQL DatabaseCreate@ DatabaseDropSQL
		DatabaseDrop@ DatabaseDump@ DatabaseDumps@ DatabaseRestoreCommand@ DatabaseRestore@
		DatabaseFind@ DatabaseSQLite@ DatabaseSQLiteBackup@ DatabaseSQLiteRestoreLine DatabaseSQLiteRows@`,
	"files": `FilesHome@ FilesList@ FilesStat@ FilesRead@ FilesMkdir@ FilesCreate@
		FilesRename@ FilesPlanRemove@ FilesRemove@ FilesPlanCompress@ FilesCompress@
		FilesSave@ FilesAccess@ FilesSearch@ FilesCancelSearch MediaURL@ MediaRelease`,
	"logs":     `LogsSearch@ LogsCancelSearch LogsAround@`,
	"snippets": "",
	"widgets":  "",
}

func mountHostBindings(ctx context.Context, p *panel, source conn.TransportSource) {
	if p.unavailable != "" {
		return
	}
	appFor := app.PanelBindings(ctx, source, p.module == "ollama" && p.local, p.monitor, p.media)
	for _, key := range strings.Fields(hostBindings[p.module]) {
		name := strings.TrimSuffix(key, "@")
		p.bindings[name] = bindHostMethod(appFor, name, key != name)
	}
}

var errorType = reflect.TypeFor[error]()

func bindHostMethod(appFor func(context.Context) *app.App, name string, hostArg bool) binding {
	method, ok := reflect.TypeFor[*app.App]().MethodByName(name)
	if !ok {
		panic("unknown embedded binding " + name)
	}
	signature := method.Type
	if hostArg && (signature.NumIn() < 2 || signature.In(1).Kind() != reflect.String) {
		panic("embedded binding does not accept a host: " + name)
	}
	return binding{signature.NumIn() - 1, func(ctx context.Context, raw []json.RawMessage) (any, error) {
		// Each generated binding keeps its desktop signature. The browser's
		// host operand must be the one synthetic id assigned to this frame.
		args := []reflect.Value{reflect.ValueOf(appFor(ctx))}
		for i, value := range raw {
			arg := reflect.New(signature.In(i + 1))
			if string(value) == "null" || json.Unmarshal(value, arg.Interface()) != nil {
				return nil, apperr.New(apperr.InvalidInput, "invalid panel binding arguments")
			}
			if hostArg && i == 0 && arg.Elem().String() != panelHostID {
				return nil, apperr.New(apperr.InvalidInput, "the panel has one bound host")
			}
			args = append(args, arg.Elem())
		}
		result := method.Func.Call(args)
		if last := len(result) - 1; last >= 0 && result[last].Type() == errorType {
			if !result[last].IsNil() {
				return nil, result[last].Interface().(error)
			}
			result = result[:last]
		}
		if len(result) == 1 {
			if result[0].Kind() == reflect.Slice && result[0].IsNil() {
				return reflect.MakeSlice(result[0].Type(), 0, 0).Interface(), nil
			}
			return result[0].Interface(), nil
		}
		return nil, nil
	}}
}
