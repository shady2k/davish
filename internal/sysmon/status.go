package sysmon

import (
	"davish/internal/platform"
)

// States of Status.
const (
	// StateUnsupported: Monitor has no collector for the server's OS.
	StateUnsupported = "unsupported"
	// StateError: the collector runs but no reading ever arrives, such as
	// PowerShell blocked by policy or /proc missing.
	StateError = "error"
)

// Reasons a Status carries for a cause the transport names: a frame shows its
// own words for them instead of the Go text of Message.
const (
	// ReasonTransportUnsupported: the transport has no telemetry capability.
	ReasonTransportUnsupported = "transport-unsupported"
	// ReasonTransportTruncated: the reading is larger than the transport carries.
	ReasonTransportTruncated = "transport-truncated"
)

// Status is the sysmon:status payload: why a server has no readings. It is
// cleared by the first sysmon:tick that follows.
type Status struct {
	ServerID string      `json:"serverID"`
	State    string      `json:"state"`
	OS       platform.OS `json:"os"`
	// Message is the technical reason, for a bug report.
	Message string `json:"message,omitempty"`
	// Reason names the cause when it is typed, so the frame can say it in the
	// reader's language; Message stays for the log.
	Reason string `json:"reason,omitempty"`
}
