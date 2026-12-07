# Embedding the Services panel

A launcher with an existing host connection can start Davish as
`davish panel --host HOST --module services --origin ORIGIN`. `HOST` is the
display label. The socket selects the connection. The panel only lists
systemd services.

Pass the embedding page's serialized origin once, for example
`--origin wails://localhost` for the Wails integration or
`--origin https://shell.example:8443` for an HTTPS shell. Use a lowercase
scheme and concrete DNS name or IPv4 address, with a port if present in the
serialized origin. Paths, wildcards and origin lists are rejected.

Listen on an absolute Unix socket path in a directory with mode `0700`,
and set the socket mode to `0600` before starting Davish. Pass the path as
`DAVISH_PANEL_SOCKET` and a fresh, cryptographically random 32-byte token
encoded as 64 hexadecimal characters as `DAVISH_PANEL_TOKEN`. The
launcher consumes the token as part of the handshake. Keep the child's
stdout private. After authentication, Davish writes one bootstrap URL
to stdout.

Load that URL in an iframe with `sandbox="allow-scripts allow-same-origin"`.
Its CSP permits framing by the launch origin. The listener also checks the
HTTP Host and any Origin header. It binds only to IPv4 loopback. Each URL
allows one page load, so open a new process and socket for a new frame. Close the bridge connection when the frame closes
or the host connection ends. This cancels outstanding work and exits the
Davish child. The launcher owns the host connection and its audit log.

## Socket frames

Each frame is one JSON object followed by a newline, under 2 MiB.
The [schema](panel-bridge.schema.json) lists the four closed object shapes.
These are the exchanges, in order.

1. Davish sends `hello` with version `2` and the launch token. The launcher
   verifies and consumes the token and replies with `hello` and version
   `2`. Close the connection if authentication fails.
2. Davish sends `services.list` with `format` set to `json` or `plain`.
   Execute only one of these fixed commands on the selected host:

   - `json`: `systemctl list-units --type=service --all --no-pager --output=json`
   - `plain`: `systemctl list-units --type=service --all --no-pager --plain --no-legend`

   Reply with `status: "ok"`, the command's exit status in `exit` (including
   127 when systemctl is unavailable), and its unparsed text in `stdout`.
   If the connection cannot run the command, reply with
   `status: "unavailable"`, `exit: 0` and `stdout: ""`. Davish requests JSON
   first and asks for plain output if a successful command did not return
   JSON. Davish parses, filters and sorts the rows.

There is one in-flight operation per connection. The launcher must cancel
its pending request when the socket closes. No command text, connection
credentials, host selector, or elevation request crosses the socket.
