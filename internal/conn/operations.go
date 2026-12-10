package conn

import (
	"context"
	"io"
)

// ExecAction is a typed request understood by a launcher-owned host.
type ExecAction interface{ execAction() }

// SystemdListUnits requests systemd service units in a known format.
type SystemdListUnits struct {
	Format string `json:"format"`
}

// SystemdStatus reads the current state of one unit.
type SystemdStatus struct {
	Unit string `json:"unit"`
}

// SystemdUptime reads the uptime of the host that owns systemd.
type SystemdUptime struct{}

// SystemdJournal reads recent journal entries for one unit.
type SystemdJournal struct {
	Unit string `json:"unit"`
}

// SystemdAct requests a named action on one unit.
type SystemdAct struct {
	Unit   string `json:"unit"`
	Action string `json:"action"`
}

// SystemdRemove requests removal conditional on the observed unit state.
type SystemdRemove struct {
	Unit     string   `json:"unit"`
	Mode     string   `json:"mode"`
	File     string   `json:"file"`
	Triggers []string `json:"triggers"`
}

func (SystemdListUnits) execAction() {}
func (SystemdStatus) execAction()    {}
func (SystemdUptime) execAction()    {}
func (SystemdJournal) execAction()   {}
func (SystemdAct) execAction()       {}
func (SystemdRemove) execAction()    {}

// StreamAction selects a long-running operation on the same bound host.
type StreamAction interface{ streamAction() }

// LogsFollow selects a journal, file or container log to follow.
type LogsFollow struct {
	Kind   string `json:"kind"`
	Target string `json:"target"`
	AsRoot bool   `json:"asRoot"`
}

// MonitorSample collects telemetry from the selected remote host.
type MonitorSample struct{}

func (LogsFollow) streamAction()    {}
func (MonitorSample) streamAction() {}

// StreamTransport is the optional streaming capability of a transport.
// Reads unblock on cancellation. Close releases the host stream.
type StreamTransport interface {
	Transport
	OpenStream(context.Context, StreamAction) (io.ReadCloser, error)
}

// OpenStream resolves the capability of the selected transport.
func OpenStream(ctx context.Context, source TransportSource, id string, action StreamAction) (io.ReadCloser, error) {
	if transport, ok := source.Transport(id).(StreamTransport); ok {
		return transport.OpenStream(ctx, action)
	}
	return nil, ErrUnsupported
}

// LogsSearch requests bounded results for a literal history query.
type LogsSearch struct {
	Kind      string `json:"kind"`
	Target    string `json:"target"`
	Query     string `json:"query"`
	MatchCase bool   `json:"matchCase"`
}

// LogsAround requests a page of lines from a file log.
type LogsAround struct {
	Path  string `json:"path"`
	From  int    `json:"from"`
	Count int    `json:"count"`
}

// MonitorReport selects one finite host report.
type MonitorReport string

// Reports used by the Monitor applet.
const (
	MonitorInfo         MonitorReport = "monitor.info"
	MonitorProcesses    MonitorReport = "monitor.processes"
	MonitorGPUProcesses MonitorReport = "monitor.gpu-processes"
)

func (LogsSearch) execAction()    {}
func (LogsAround) execAction()    {}
func (MonitorReport) execAction() {}
