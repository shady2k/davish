# Embedding the Services panel

A launcher with an existing host connection can start Davish as
`davish panel --host HOST --module services`. `HOST` is the display label.
The socket selects the connection. The panel only lists systemd services.

Listen on an absolute Unix socket path in a directory with mode `0700`,
and set the socket mode to `0600` before starting Davish. Pass the path as
`DAVISH_PANEL_SOCKET` and a fresh, cryptographically random 32-byte token
encoded as 64 hexadecimal characters as `DAVISH_PANEL_TOKEN`. The
launcher consumes the token as part of the handshake. Keep the child's
stdout private. After authentication, Davish writes one bootstrap URL
to stdout.

Load that URL in an iframe with `sandbox="allow-scripts allow-same-origin"`.
Its CSP permits framing by `wails://localhost`. The listener binds only
to IPv4 loopback. Each URL allows one page load, so open a new process and
socket for a new frame. Close the bridge connection when the frame closes
or the host connection ends. This cancels outstanding work and exits the
Davish child. The launcher owns the host connection and its audit log.

## Socket frames

Each frame is one JSON object followed by a newline, under 2 MiB.
The [schema](panel-bridge.schema.json) lists the four closed object shapes.
These are the exchanges, in order.

1. Davish sends `hello` with version `1` and the launch token. The launcher
   verifies and consumes the token and replies with `hello` and version
   `1`. Close the connection if authentication fails.
2. Davish sends `services.list`. The launcher returns a result with
   `status` equal to `ok`, `tool_missing` when systemctl is unavailable, or
   `unavailable` when the connection cannot provide services. Return the
   service rows sorted by name, or an empty array for either error status.

There is one in-flight operation per connection. The launcher must cancel
its pending request when the socket closes. No command text, connection
credentials, host selector, or elevation request crosses the socket.
