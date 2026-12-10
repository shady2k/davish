# Embedding a Davish module

Launch `davish panel --host LABEL --module services --origin ORIGIN` from an
application that already owns the host connection. `LABEL` is displayed in the
frame. The launcher selects the host and retains authority over it. See the [transport decision](decisions/host-transport-capabilities.md)
for the supported capabilities. The frame
mounts Davish's Services module with its read-only list, filters and search.

Use one serialized embedding origin, such as `https://shell.example:8443`.
The panel accepts a lowercase scheme and a concrete hostname or IPv4 address,
with the port from the serialized origin if present.

Create an absolute Unix socket in a directory with mode `0700`, then set the
socket mode to `0600`. Pass the path in `DAVISH_PANEL_SOCKET` and a fresh,
cryptographically random 32-byte token in `DAVISH_PANEL_TOKEN` as 64 hexadecimal
characters. The launcher verifies and consumes the token once. Keep the
child's stdout private. Davish writes one bootstrap URL after authentication
and version agreement, or exits with an error before writing a URL.

Load the URL once in an iframe with
`sandbox="allow-scripts allow-same-origin allow-forms"`. Davish binds to IPv4
loopback and checks the HTTP Host, Origin and frame ancestry. The page loads
its assets and its module API from that same origin. The embedding origin is
never this one, so the frame is a third-party frame: WebKit trims its referrer
to the origin before any of its requests leave the frame, and Davish accepts
that, because the one-use nonce in the URL, the Host and the Origin are the
boundary and a client that has the URL can send any referrer. Start a new child
and socket for each frame.

## Appearance

Set `DAVISH_PANEL_THEME` to `light` or `dark` in the child environment for
the initial palette. To update an open frame, send `{ type: "davish.panel.theme", theme: "dark" }` or its
light equivalent with `frame.contentWindow.postMessage`. Use the origin of
the bootstrap URL as the target. The frame accepts updates from its parent
and applies them without reloading the applet.

## Socket protocol

Both peers speak `davish-panel-v3`. The [frame schema](panel-bridge.schema.json)
defines the closed shapes. Send one UTF-8 JSON object per newline, with each
line, including its newline, smaller than 2 MiB. Unknown fields and error
codes are invalid.

1. Davish sends `{"op":"hello","version":"davish-panel-v3","token":"…"}`.
   After verifying that version and consuming the launch token, the launcher
   replies with `{"op":"hello","version":"davish-panel-v3"}`. Close the socket
   on failure. Each socket serves only the module and connection the launcher
   selected for this frame.
2. Davish sends `{"op":"systemd.list-units","format":"json"}` or the same
   operation with format `plain`. Match the requested format to the fixed
   command below and run it as the selected session user.

   - `json` uses `systemctl list-units --type=service --all --no-pager --output=json`.
   - `plain` uses `systemctl list-units --type=service --all --no-pager --plain --no-legend`.

   Execute these commands through the launcher's allowlisted host operation.
   Each command takes zero input and needs neither a shell nor elevation.
   On a local target, run on the local machine as the ordinary user. On an SSH
   target, run on the selected connection. Davish never dials a host in this
   mode. Report a missing `systemctl` as exit 127 and a failed manager
   invocation with its nonzero exit and stderr.

3. Reply with the same operation and the complete `exit`, `stdout` and
   `stderr`, or the same operation and one `error`:

   - `cancelled` when the launcher cancelled the operation.
   - `deadline` when it could not finish within its deadline.
   - `disconnected` when the bound connection ended.
   - `denied` when the bound principal may not run it.
   - `unsupported` when the operation is unavailable on the selected host.
   - `truncated` when either stream was clipped or the response would exceed
     the frame limit. Omit partial output.
   - `failed` when the launcher otherwise could not execute it.

Davish requests JSON first and retries with the plain format if a successful
command returned the table used by older systemd. Davish parses, filters and
sorts the rows with the same service used in the desktop app. Missing systemd
or an unavailable manager appears as an error in the module.

There is one in-flight operation per socket. The launcher must close the socket
on frame close or connection revocation and cancel its pending operation when
the socket closes. Peer closure ends a child with an open bridge and
cancels its HTTP handlers. The launcher owns the child process lifetime
even after the child retires a timed-out bridge.

An HTTP request can time out while its host operation is still in flight.
The page displays the timeout and stays open. A refresh waits for the old
reply to be discarded before sending another operation. It has its own
deadline, including any time spent waiting for the previous reply. If no
reply arrives within 35 seconds of starting the exchange, the child closes
the bridge socket. The page stays open and refresh reports
`CONN_NOT_CONNECTED`. Reopen the frame to establish a new bridge.
