# Rex / Spot network CLI diff

Reference: Rex 1.1.0-snapshot.3555 (Linux amd64); Spot built from this branch. `rex`/`Rex` are mapped to `spot`/`Spot`; help lines have trailing spaces stripped. Runtime transcripts replace the explicit Unix socket with `<SERVER>`, the invitation with `[LINK]`, and its expiration with `[TIME]`. Status queries and mutations ran on isolated idle lab servers. Output combines stdout and stderr; `exit=` is the command status.

## Historical help diff

```diff

### server tailscale
--- Rex
+++ Spot
@@ -23,2 +22,0 @@
-      --color WHEN        set color WHEN to auto, always, or never (default auto)
-  -v, --verbose count     increase diagnostic verbosity (repeatable)

### server tailscale on
--- Rex
+++ Spot
@@ -34,2 +33,0 @@
-      --outbound               also let commands and apps on this machine reach tailnet hosts
-                               through the node
@@ -45,2 +42,0 @@
-      --color WHEN        set color WHEN to auto, always, or never (default auto)
-  -v, --verbose count     increase diagnostic verbosity (repeatable)

### server tailscale off
--- Rex
+++ Spot
@@ -20,2 +19,0 @@
-      --color WHEN        set color WHEN to auto, always, or never (default auto)
-  -v, --verbose count     increase diagnostic verbosity (repeatable)

### server tailscale login
--- Rex
+++ Spot
@@ -17,2 +16,0 @@
-      --color WHEN        set color WHEN to auto, always, or never (default auto)
-  -v, --verbose count     increase diagnostic verbosity (repeatable)

### server tailscale logout
--- Rex
+++ Spot
@@ -17,2 +16,0 @@
-      --color WHEN        set color WHEN to auto, always, or never (default auto)
-  -v, --verbose count     increase diagnostic verbosity (repeatable)

### server tailscale rename
--- Rex
+++ Spot
@@ -18,2 +17,0 @@
-      --color WHEN        set color WHEN to auto, always, or never (default auto)
-  -v, --verbose count     increase diagnostic verbosity (repeatable)

### server tailscale pair
--- Rex
+++ Spot
@@ -19,2 +18,0 @@
-      --color WHEN        set color WHEN to auto, always, or never (default auto)
-  -v, --verbose count     increase diagnostic verbosity (repeatable)

### pair
--- Rex
+++ Spot
@@ -19,5 +19,2 @@
-called on the server. Once paired, Spot adds it to the host list, so you
-can use -S to reach it by name. You can change the host list label with
---name or spot hosts edit later.
-
-You can run spot pair with ssh with -S to pair a remote machine.
called on the server. Once paired, you can use -S to reach it by name.
Set the host label with --name.
@@ -47,2 +43,0 @@
-      --color WHEN        set color WHEN to auto, always, or never (default auto)
-  -v, --verbose count     increase diagnostic verbosity (repeatable)

### pair list
--- Rex
+++ Spot
@@ -24,2 +23,0 @@
-      --color WHEN        set color WHEN to auto, always, or never (default auto)
-  -v, --verbose count     increase diagnostic verbosity (repeatable)

### pair remove
--- Rex
+++ Spot
@@ -22,2 +21,0 @@
-      --color WHEN        set color WHEN to auto, always, or never (default auto)
-  -v, --verbose count     increase diagnostic verbosity (repeatable)

### pair confirm
--- Rex
+++ Spot
@@ -20,2 +19,0 @@
-      --color WHEN        set color WHEN to auto, always, or never (default auto)
-  -v, --verbose count     increase diagnostic verbosity (repeatable)

### pair reject
--- Rex
+++ Spot
@@ -20,2 +19,0 @@
-      --color WHEN        set color WHEN to auto, always, or never (default auto)
-  -v, --verbose count     increase diagnostic verbosity (repeatable)

### pair close
--- Rex
+++ Spot
@@ -23,2 +22,0 @@
-      --color WHEN        set color WHEN to auto, always, or never (default auto)
-  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## Runtime cases

### Rex (normalized)

```text
$ spot server tailscale --json
Error: unknown flag: --json

Usage:
  spot server tailscale [command] [flags]

Run "spot server tailscale --help" for more information.
exit=2

$ spot server tailscale on --control-url file:///tmp/control
Error: invalid tailscale control URL "file:///tmp/control": scheme must be http or https

Usage:
  spot server tailscale on [flags]

Run "spot server tailscale on --help" for more information.
exit=2

$ spot server tailscale on --advertise-tag tag:lab
Error: --advertise-tag requires --allow-tailnet-members

Usage:
  spot server tailscale on [flags]

Run "spot server tailscale on --help" for more information.
exit=2

$ spot server tailscale off --json
{
  "state": "disabled",
  "allow_tailnet_members": false
}
exit=0

$ spot server tailscale login
Error: stream response "control-1" failed: enable Tailscale before requesting a sign-in link (status=409 code=conflict)
exit=1

$ spot server tailscale logout
tailscale: disabled
exit=0

$ spot server tailscale rename lab
Error: stream response "control-1" failed: enable Tailscale before renaming it, or pass the hostname when enabling it (status=409 code=conflict)
exit=1

$ spot server tailscale pair
Error: tailscale is off (turn it on with 'spot -S <SERVER> server tailscale on')
exit=1

$ spot pair https://example.invalid
Error: unknown command "https://example.invalid" for "spot pair"

Usage:
  spot pair [LINK] [flags]

Run "spot pair --help" for more information.
exit=2

$ spot pair close
The pairing link no longer works.
exit=0

$ spot pair list --json
{
  "pairing": {
    "state": "off"
  }
}
exit=0

$ spot pair --no-wait
Run this on the other device:

  spot pair '[LINK]'

The link pairs one device, and works until [TIME].
When the device asks, see its code with 'spot -S <SERVER> pair list', and answer with 'spot -S <SERVER> pair confirm CODE' or 'spot -S <SERVER> pair reject CODE'.
exit=0

$ spot pair close --json
{
  "pairing": {
    "state": "on"
  }
}
exit=0

$ spot pair confirm 000000
Error: no device is waiting to pair
exit=3

$ spot pair reject 000000
Error: no device is waiting to pair
exit=3

$ spot pair remove absent
Error: no paired device has the ID or name "absent"
exit=3
```

### Spot

```text
$ spot server tailscale --json
Error: unknown flag: --json

Usage:
  spot server tailscale [command] [flags]

Run "spot server tailscale --help" for more information.
exit=2

$ spot server tailscale on --control-url file:///tmp/control
Error: invalid tailscale control URL "file:///tmp/control": scheme must be http or https

Usage:
  spot server tailscale on [flags]

Run "spot server tailscale on --help" for more information.
exit=2

$ spot server tailscale on --advertise-tag tag:lab
Error: --advertise-tag requires --allow-tailnet-members

Usage:
  spot server tailscale on [flags]

Run "spot server tailscale on --help" for more information.
exit=2

$ spot server tailscale off --json
{
  "state": "disabled",
  "allow_tailnet_members": false
}
exit=0

$ spot server tailscale login
Error: stream response "control-1" failed: enable Tailscale before requesting a sign-in link (status=409 code=conflict)
exit=1

$ spot server tailscale logout
tailscale: disabled
exit=0

$ spot server tailscale rename lab
Error: stream response "control-1" failed: enable Tailscale before renaming it, or pass the hostname when enabling it (status=409 code=conflict)
exit=1

$ spot server tailscale pair
Error: tailscale is off (turn it on with 'spot -S <SERVER> server tailscale on')
exit=1

$ spot pair https://example.invalid
Error: unknown command "https://example.invalid" for "spot pair"

Usage:
  spot pair [LINK] [flags]

Run "spot pair --help" for more information.
exit=2

$ spot pair close
The pairing link no longer works.
exit=0

$ spot pair list --json
{
  "pairing": {
    "state": "off"
  }
}
exit=0

$ spot pair --no-wait
Run this on the other device:

  spot pair '[LINK]'

The link pairs one device, and works until [TIME].
When the device asks, see its code with 'spot -S <SERVER> pair list', and answer with 'spot -S <SERVER> pair confirm CODE' or 'spot -S <SERVER> pair reject CODE'.
exit=0

$ spot pair close --json
{
  "pairing": {
    "state": "off"
  }
}
exit=0

$ spot pair confirm 000000
Error: no device is waiting to pair
exit=3

$ spot pair reject 000000
Error: no device is waiting to pair
exit=3

$ spot pair remove absent
Error: no paired device has the ID or name "absent"
exit=3
```

The Spot `pair --no-wait` and following close above were recaptured after correcting relay-region persistence. An earlier run could not start Spot's pairing transport. The historical close difference above is now covered by a Spot regression test: the close response reports `on` without an open window, and the following list reports `off`. A later live certificate test found and corrected the Tailscale pairing URL JSON indentation.

## Current CLI comparison

All seven Tailscale help pages and all six account-free pairing help pages were compared with both `--color never` and `--color always`. The only normalized help difference, in both modes, is:

```diff
--- Rex pair
+++ Spot pair
@@
-You can run spot pair with ssh with -S to pair a remote machine.
-
 Usage:
   spot pair [LINK] [flags]
```

Spot accepts repeated `-v` and uses it to enable debug logging on `server run` unless `--log-level` was given explicitly. Rex emitted no additional output for the tested `-vvv pair list` and `-vvv pair --no-wait` invocations. Diagnostics and color outside the networking help and networking errors were not exhaustively compared.

On an isolated Spot server, `tailscale on --outbound --json` returned `{"state":"starting","outbound":true}`. The local tailnet dial route returned 409 for a registered address before enrollment and 403 for an unregistered address. Repeating `on` without the flag cleared outbound while the node was still awaiting login. The route uses a same-user Unix connection and a host-list allowlist; it does not install OS routes. Automatic routing was wired for the main CLI control path, not every data path. A successful outbound stream through an enrolled node was not exercised.

The [loopback ACME test](tailscale-parity.md#loopback-acme-test) verified inbound HTTPS; neither terminal QR was scanned. Spot entries now appear in `hosts`, can be renamed, checked, and removed, and support replacement with ordinary endpoints when a host-list server is available. Spot does not mirror Rex's home synchronization or retain extra endpoints alongside a pairing. SSH pairing and exhaustive terminal interaction parity are not established.
