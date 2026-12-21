# Rex / Spot network CLI diff

Reference: Rex 1.1.0-snapshot.3555 (Linux amd64); Spot built from this branch. `rex`/`Rex` are mapped to `spot`/`Spot`; help lines have trailing spaces stripped. Runtime transcripts replace the explicit Unix socket with `<SERVER>`, the invitation with `[LINK]`, and its expiration with `[TIME]`. Status queries and mutations ran on isolated idle lab servers. Output combines stdout and stderr; `exit=` is the command status.

## Help: normalized unified diff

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

This is not an exhaustive parity result. See [the loopback ACME test](tailscale-parity.md#loopback-acme-test) for verified HTTPS and the remaining QR scan gap. Interactive invitation and confirmation wording and named success messages have been aligned to the observed Rex text, but IDs and all interactive paths have not been compared. `--outbound` requires host-side tailnet routing; the Spot tsnet listener only accepts inbound traffic. Spot does not implement Rex's global color/verbosity controls, and paired labels are stored separately from `spot hosts`.
