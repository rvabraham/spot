# Local tailnet HTTPS lab

- Install Headscale **v0.30.0-alpha.1** (commit `332a37e8`); v0.29.8 lacks `dns.certificates`.
  On Apple Silicon use the `headscale_0.30.0-alpha.1_darwin_arm64` release binary.
- Install Pebble **2.3.1**: Ubuntu 22.04 package `2.3.1+ds-1`. On macOS, from the
  Pebble `v2.3.1` source directory, build with
  `GOTOOLCHAIN=go1.22.12 CGO_ENABLED=1 go build -ldflags=-linkmode=external ./cmd/pebble`
  (requires the Xcode command-line tools).
- Install BIND, including `named`, `dig`, and `tsig-keygen`: Ubuntu
  `bind9 bind9-dnsutils` (9.18), macOS `brew install bind` (9.20; add
  `$(brew --prefix)/sbin` to `PATH` if needed).
- Put these binaries, OpenSSL, curl, Rex, Spot, and Go (see `server/go.mod`) on
  PATH. Override binaries with `HEADSCALE`, `PEBBLE`, `BIND_NAMED`, `REX`, `SPOT`.
  For pairing, set `REX` to a binary whose `pair --help` shows the pairing
  command (verified with 1.1.0-preview.1; 1.0.1 lacks the client command).

1. Run `./up.sh` in this directory. It creates local TLS/TSIG/enrollment keys,
   starts the three services, and generates `trust.pem`.
2. In separate terminals run `./run-rex.sh` and `./run-spot.sh`.
3. Run `./verify.sh`. A third node checks trusted HTTPS, WSS, and same- and
   cross-origin requests on both servers.
4. Stop the foreground servers, then run `./down.sh`.

State defaults to `./.lab` in this directory. Use the same absolute `LAB_DIR`
in all terminals if overriding it; use a fresh, short path for a clean test.
On Ubuntu, if AppArmor blocks BIND writes, use a private, user-writable lab
directory under `/var/lib/bind`. Don't share or commit generated lab state.
On macOS, use a short absolute path under your home directory so the private
Unix sockets fit the system path limit. The Rex runner uses a private home
directory in addition to its explicit state directory and socket.

To exercise account-free pairing in either direction, open the invitation
with `-S unix://$LAB_DIR/spot/node.sock pair --json` or
`-S unix://$LAB_DIR/rex/node.sock pair --json`; don't print or save the link
outside the private lab. Join with `pair LINK` in the other client, compare its
approval code with the inviting server's `server.status` pairing request,
then run `pair confirm ID` against the same explicit inviting socket. Check
the authenticated connection with `-S LABEL api call server.whoami '{}'`.
Give the Spot client a private `XDG_STATE_HOME`. Rex's client expects a local
helper to register the paired host: run it with a separate private `HOME`
and `XDG_STATE_HOME`, and explicitly launch its helper at
`$HOME/Library/Application Support/rex/server.sock` with
`--state-dir "$XDG_STATE_HOME/rex"` before joining; use
`REX_AUTOSTART=false` to avoid launching anything else. If the label isn't
resolved, use the `pair://ID` endpoint from the private client's host list.

Set `DNS_PORT` (15353), `ACME_PORT` (14000), `ACME_MGMT_PORT` (15000), and
`CONTROL_PORT` (18650) consistently across terminals to avoid port conflicts.
The runners set `TS_DEBUG_ACME_DIRECTORY_URL=https://127.0.0.1:14000/dir`,
`SSL_CERT_FILE=$LAB_DIR/trust.pem`, and pass
`--tailscale-control-url http://127.0.0.1:18650` by default. Pebble resolves
DNS-01 records through BIND; Headscale updates that zone via RFC2136.
