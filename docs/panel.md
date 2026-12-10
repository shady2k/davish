# Embedding a Davish module

Launch `davish panel --host LABEL --module ID --origin ORIGIN` from an
application that already owns the host connection. `LABEL` is displayed in the
frame. The launcher selects the host and retains authority over it. See the [transport decision](decisions/host-transport-capabilities.md)
for the supported capabilities. Davish mounts the selected applet and exposes its scoped bindings. It refuses
an unavailable module ID before announcing a URL.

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

Both peers speak `davish-panel-v4`. The [frame schema](panel-bridge.schema.json)
defines the closed request, response and event shapes. Write one UTF-8 JSON
object per line, with each line including its newline smaller than 4 MiB.

Authenticate before using the bootstrap URL. The launcher verifies the child's
version and consumes the token in `hello`. Its reply confirms the version and
identifies the bound host as local or SSH. A missing or incompatible handshake
ends startup. The selected host, applet and connection lifetime are set by
the launcher when it creates the socket.

Finite requests carry a request ID and a typed operation. Davish accepts only
the matching result or operation error. The launcher owns approval and
execution, including their deadline. For a Services action or a file mutation,
the launcher must return cancellation when approval expires, reject confirmation
after expiry and keep serving the frame. Davish waits for this result and
holds the finite request slot while the action is pending. Refresh can send a
new request after the action finishes or is cancelled. Short reads have an
independent response watchdog. A timed-out HTTP read drains its reply before
the slot can be reused. A bridge that stops replying to such a read is retired
and the open page reports connection loss.

Logs history search shares the socket but has its own request slot on both
peers. When the browser stops waiting, Davish sends `exec.cancel` with the
search ID. The launcher cancels the corresponding host operation and sends
the terminal `exec` reply with the same ID. Cancellation after completion is
ignored. Short requests can finish while the search is running or cancelling.

`file.list` includes each symlink's stored target and whether it resolves to
a directory. The filesystem owner supplies those fields with the listing.
`file.rename` requires atomic no-replace semantics at that same owner, even
if the destination first appeared while approval was pending. The owner
returns `already_exists` and leaves both entries intact. `policy_denied`
applies to the requested operation, while `permission_denied` reports
filesystem access failure.

Logs follow and remote Monitor sampling use cancellable streams on the same
socket, with queues independent of finite replies. Cancelling a Logs request
releases its stream even while the applet is waiting for its first line. The
launcher distinguishes normal end from failure. On a local target, Monitor
uses the native listener-side collector.

On frame close or connection revocation, the launcher closes the socket and
cancels pending work, including confirmation and streams. Peer closure ends
the child and cancels its HTTP handlers. The launcher owns the child's process
lifetime.
