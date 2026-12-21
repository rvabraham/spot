# Local tailnet HTTPS lab

- Install Headscale **v0.30.0-alpha.1** (commit `332a37e8`); v0.29.8 lacks `dns.certificates`.
- Install Pebble **2.3.1**: Ubuntu 22.04 package `2.3.1+ds-1`, or
  `go install github.com/letsencrypt/pebble/v2/cmd/pebble@v2.3.1`.
- Install BIND **9.18** (tested on 9.18.39), including `named`, `dig`, and
  `tsig-keygen`: Ubuntu `bind9 bind9-dnsutils`, macOS `brew install bind`.
- Put these binaries, OpenSSL, curl, Rex, Spot, and Go (see `server/go.mod`) on
  PATH. Override binaries with `HEADSCALE`, `PEBBLE`, `BIND_NAMED`, `REX`, `SPOT`.

1. Run `./up.sh` in this directory. It creates local TLS/TSIG/enrollment keys,
   starts the three services, and generates `trust.pem`.
2. In separate terminals run `./run-rex.sh` and `./run-spot.sh`.
3. Run `./verify.sh`. A third node checks trusted HTTPS and WSS on both servers.
4. Stop the foreground servers, then run `./down.sh`.

State defaults to `./.lab` in this directory. Use the same absolute `LAB_DIR`
in all terminals if overriding it; use a fresh, short path for a clean test.
On Ubuntu, if AppArmor blocks BIND writes, use a private, user-writable lab
directory under `/var/lib/bind`. Don't share or commit generated lab state.

Set `DNS_PORT` (15353), `ACME_PORT` (14000), `ACME_MGMT_PORT` (15000), and
`CONTROL_PORT` (18650) consistently across terminals to avoid port conflicts.
The runners set `TS_DEBUG_ACME_DIRECTORY_URL=https://127.0.0.1:14000/dir`,
`SSL_CERT_FILE=$LAB_DIR/trust.pem`, and pass
`--tailscale-control-url http://127.0.0.1:18650` by default. Pebble resolves
DNS-01 records through BIND; Headscale updates that zone via RFC2136.
