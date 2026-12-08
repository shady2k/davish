# Host transport capabilities

## Context

Standalone host features need both bounded operations and live resources.
An embedding launcher can provide the bounded operations for one host
through its desktop integration.

## Decision

One selected host supplies an operation transport. Audited commands use Exec,
and buffered files use FileOps. The file editor also requests the optional
Filesystem capability for link inspection, directory changes and backups that
preserve file attributes. Its versioned saves use FileOps.Write and the same
atomic replacement as unversioned saves. A buffered read requests file
metadata only if its caller uses it.

These operations leave the buffered transport when their lifetime or data
flow requires a different contract.

- Terminal and the remote Monitor retain an SSH session across multiple
  messages. Terminal needs interactive I/O and resize. Monitor consumes
  successive samples under one cancellation scope. Its system information
  and process probes share the standalone collector's POSIX and PowerShell
  launch strategy. The embedded Monitor capability needs that strategy as well
  as streaming snapshots.
- The Logs app follows a journal across multiple reads with cancellation.
  A Docker Logs snapshot is bounded by its requested line count and stays
  on Exec. The framed panel protocol applies its own byte limit.
- Browser, tunnels and Ollama need bidirectional connections with independent
  reads and writes and a close operation.
- Viewer serves seekable HTTP media ranges. Transfer jobs send data
  incrementally, report progress and observe cancellation between chunks.
  Copies can keep two host streams open at once. These consumers use the
  standalone streaming SFTP capability.

## Consequences

The panel bridge advertises buffered service listing. Stream capabilities
need separate lifetime and cancellation contracts before an embedding
launcher can supply them.
