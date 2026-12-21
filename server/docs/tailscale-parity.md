# Rex Tailscale and pairing observations

## Reference and architecture

Tested Linux amd64 archives from the [official installer](https://www.superlogical.com/rex/docs/linux/installation.md), verifying each release manifest's SHA-256 before extracting:

| Channel | Version | Build commit | Architecture |
| --- | --- | --- | --- |
| Stable | 1.0.1 (API 31) | `fd6318a2a8b1aeb29f554dc25d55aaaa8febbdb0` | tsnet in `rex` |
| Preview | 1.1.0-preview.1 (API 57) | `02a71f8d80f447056db11c4e078819b9c95f2077` | `rex-net-tailscale` and `rex-net-pair` helpers beside `rex` |
| Snapshot | 1.1.0-snapshot.3555 (API 57) | `93207f86c449aad5287accf808781c9aa19e989a` | Separate helpers |

The [changelog](https://www.superlogical.com/rex/changelog) says that when a preview helper is absent, its feature is disabled. `go version -m` reports Tailscale `v1.106.4` in the preview helper; `strings` finds `TS_AUTHKEY` there and in stable, but that does not establish that environment enrollment is supported by the CLI. The user-facing reference is [Remote Access](https://www.superlogical.com/rex/docs/linux/remote-access.md), the [CLI reference](https://www.superlogical.com/rex/docs/reference/cli.md), the [release announcement](https://www.superlogical.com/updates/rex-available-to-everyone), and [Device Policy](https://www.superlogical.com/rex/docs/server/device-policy.md).

## Command contract and observations

All six subcommands accept `--json`. Mutation JSON is the unwrapped Tailscale status; e.g. a clean `off` or `logout` returns `{"state":"disabled","allow_tailnet_members":false}`.

| Command | Rex contract and observed result |
| --- | --- |
| `on` | `--hostname NAME`, `--allow-tailnet-members`, `--auth-key-file FILE` (`-` for stdin), repeated `--advertise-tag TAG`, `--control-url URL`. Default name `rex`. Returns `starting` before enrollment; changes apply only for this server run. Repeated calls succeed without switching control servers. A `file:` control URL or tags without tailnet-member admission fail with usage and exit 2. Preview rejects invalid DNS labels at the RPC boundary; stable accepted an invalid initial hostname in this trial. |
| `off` | Stops serving but saves the enrollment; idempotent. |
| `login` | Off: exit 1, conflict (`enable Tailscale before requesting a sign-in link`). On: requests and reports the sign-in link if available. Headscale preview supplied a `/register/…` URL; it is not published here. |
| `logout` | Off: succeeds and preserves any saved enrollment. Active logout stops serving and requires a fresh login next time. |
| `rename NAME` | Off: exit 1, conflict. On: a DNS label of 1–63 ASCII letters, digits or hyphens; no leading/trailing hyphen. Invalid `invalid.name` returned bad request while on. DNS changes need not appear in the command response immediately. |
| `pair` | Reads server status, not a credential exchange. Needs `running` and an available HTTPS address. Off: exit 1; also observed a distinct sign-in-required error. The QR encodes the HTTPS address only. |

State underneath the supplied `--state-dir` was `tsnet/node` for the default control server and `tsnet/node-c67215e283eb7b86` for `http://127.0.0.1:18644`. `tailscaled.state` and `tailscaled.log{.conf,1.txt,2.txt}` were mode `0600`. Preview `server status --json` exposed `control_url` for that alternate control server.

Remote Access documents that MagicDNS and HTTPS certificates are necessary; only the owner is admitted by default. A tagged node has no individual owner, so enabling it requires `--allow-tailnet-members`. Allowing members does not override the tailnet's ACLs. The app reports approval pending separately from sign-in according to the CLI. Tailscale device approval and Tailnet Lock are control-plane features; they have not been exercised on a hosted tailnet.

## Device pairing is separate

[`rex pair`](https://www.superlogical.com/rex/docs/reference/cli.md#rex-pair) works without a tailnet. It opens one five-minute invitation and the device owner compares a six-digit code before confirmation. `--json`, `--no-wait`, or noninteractive stdin print an invitation and exit rather than waiting; the invitation can still be answered via `rex pair confirm` or `reject`. `list`, `remove`, and `close` complete the lifecycle. On the preview, `rex pair --json` returned a `rex://pair` link and `pairing.state: on` with `open_until`; `list --json` reported the open window and `close --json` removed it. Invitation contents are not recorded.

The [privacy documentation](https://www.superlogical.com/rex/docs/security/privacy.md#pairing) identifies Tailcat and a Superlogical agreement to use Tailscale's global relay fleet. That relay access is distinct from Headscale or a Tailscale account. The two pairing commands therefore cannot stand in for each other.

A capture during a two-instance Rex pairing observed relay/discovery traffic on TCP 443 and UDP 3478. The header-only capture reported 506 packets captured and zero kernel drops. It did not reveal the protected application message formats. The observed Rex state files were `devices.json` and `tunnel.json` (both mode `0600`), and `relay-list.json` (mode `0644`). The precise persistence format of the Rex token was not established. Spot uses its own invitation and application handshake over Tailcat, not Rex's pairing format; the two directions of Rex↔Spot interoperability were not verified. Spot stores its server identity and confirmed devices in `pairing/server.json` and its client identity and paired address in a label-keyed file under `pairing/hosts/`, both mode `0600`. Spot's single-use invitation token expires after five minutes and is not persisted.

The snapshot pairing helper identifies itself as `go.superlogical.com/rex/cmd/rex-net-pair`; its Go build metadata lists Tailcat `v0.8.1-0.20261202035541-1fde77416500` and Tailscale `v1.106.4`, plus WireGuard and peer credential packages. It retains `.gopclntab` but has no standard symbol section. Local verbose CLI output showed the normal invitation and approval prompts, not the on-wire contract. These observations identify dependencies, not the invitation encoding or verification contract, the application framing and message schema for request/code/decision, or the identity and token persistence semantics. Recovery from protected traffic was not attempted. Neither Rex↔Spot direction was implemented or tested.

The [device policy](https://www.superlogical.com/rex/docs/server/device-policy.md) distinguishes `allow_remote_access` (blocks all remote features), `allow_tailscale`, `allow_pairing`, and `websocket_origins`; an origin-pattern policy compares the configured pattern literally, case-insensitively. On Linux the Rex policy file is `/etc/rex/device-policy.jsonc`. The preview changelog reports live enforcement, including closing newly forbidden listeners and WebSocket connections.

## Account and Headscale

Tailscale's public signup screen offered Google, Microsoft, GitHub, Apple and OIDC, with no standalone passkey signup. [Tailscale's passkey documentation](https://tailscale.com/docs/integrations/identity/passkeys) requires an existing tailnet invitation for a new passkey identity. GitHub's create-account path stopped at **Verification Required**, citing unusual device/network activity. No account or personal identity was used. The screenshot is outside the repository at `~/.local/share/rex-parity/lab/github-verification.png`.

Headscale v0.29.8 ran locally at `127.0.0.1:18644` (`/health` returned `{"status":"pass"}`). Both Rex builds enrolled distinct nodes using separate one-time keys. After enrollment both reported that the control server did not issue HTTPS certificates, disabled the listener, and left the local server running. That result did not exercise successful HTTPS, a second-node Rex connection, or a tailnet QR scan. The diagnostic recommends `dns.certificates` and `dns.challenge.provider`; the upstream v0.29.8 example does not provide those settings.

With Headscale v0.30.0-alpha.1, a config enabling `dns.certificates` with the Cloudflare DNS challenge provider failed `headscale check all`: `invalid DNS provider configuration for cloudflare: missing api_token`. No provider credential was available. The local RFC2136 test below did not require a hosted provider.

### Loopback ACME test

- Headscale v0.30.0-alpha.1 listened on `127.0.0.1:18650` with MagicDNS and `dns.certificates.enabled` for `certs.example.test`. It used the `rfc2136` provider with a test-only TSIG key to update a BIND primary on `127.0.0.1:15353`. Pebble 2.3.1 used that same DNS address for validation. None of the lab endpoints was publicly exposed.
- Rex snapshot and Spot both accepted `TS_DEBUG_ACME_DIRECTORY_URL=https://127.0.0.1:14000/dir`. `SSL_CERT_FILE` pointed at a process-local bundle with the Pebble HTTPS certificate, its issuing root, and the ordinary system roots. Enrollment keys stayed in private local files.
- Both servers showed `running` with an available URL. `server tailscale pair --json` returned their HTTPS URLs, and the terminal commands printed a QR and the URL. No mobile scan was performed.
- A third, independently enrolled tsnet node used the Pebble root and the MagicDNS names. Before rename, both URLs returned HTTP 426 on a plain GET of `/api/control` after certificate verification. After rename, the new URLs also negotiated `rex.control.v1` over WSS and returned a successful `server.status` reporting `running`. BIND logged the four DNS-01 challenge names; Pebble logged four issued certificates.
- Both serving nodes accepted `server tailscale logout --json`, returned `disabled`, and no longer reported HTTPS. Headscale then listed both nodes as offline with expired enrollment. A repeat GET from the third node did not complete for either name before its eight-second timeout.

## Spot comparison

| Command or flow | Rex on Linux | Spot on the same lab |
| --- | --- | --- |
| `on`, enrollment | Enrolled in Headscale, then disabled the HTTPS listener because the server did not offer certificate domains. | Same result. Headscale listed the Spot node after enrollment with a one-time key read from stdin. Both implementations used the same custom-server suffix and mode `0600` files. |
| `off` | Idempotent; preserves enrollment. | Disabled status observed. Re-enabling on the same control URL reused the saved enrollment. |
| `login` | Returned a Headscale registration URL when ready. | Reached `needs_login` and returned a URL on retry with a fresh state directory. |
| `rename` | Fully joined node switched to the new MagicDNS name; a separate node reached the API there over WSS. | Same result. |
| `logout` | Fully serving node returned disabled; Headscale listed the enrollment expired and offline. | Same result. |
| `server tailscale pair`, second-node HTTPS | Returned live Pebble-backed HTTPS URL and rendered a terminal QR. An independent node verified the certificate and reached the API. | Same result. Neither QR was scanned on a mobile client. |
| `on --outbound` | Accepts the flag and returns `outbound: true`. Documents a local host-list-restricted TCP upgrade rather than an OS route. | Flag, status, reconfiguration on a repeated `on`, local route admission/refusal, and TCP relay are implemented. The live smoke test covered pre-enrollment refusal, not a successful relay through an enrolled node. |
| Color, verbosity, and paired hosts | Global color and repeatable verbosity; paired entries participate in hosts commands. | Networking help/errors honor color; repeatable verbosity enables server debug logging. Paired entries participate in listing, edit, check, and removal. Exact global rendering, SSH pairing, and home synchronization remain unmatched. |
| Account-free device pairing | Snapshot matched the six-digit codes on two Rex instances; confirmation registered one device and the client reached the server by host label. | Spot↔Spot displayed matching six-digit codes, confirmed one device, and reached `server status` and `ls` by host label. A later CLI test saw a transport restart error; after storing the full relay region instead of the decoded numeric ID, repeated open/close and `--no-wait` tests passed on that server. |
| Device policy | Refused `on` with `allow_tailscale: false`. Device approval and Tailnet Lock not exercised. | Refused `on` and stopped an active node after the same restriction was installed. `allow_pairing: false` and `minimum_version: "1.1.0"` on an unversioned build each blocked a new invitation and existing host-label access in the lab. Approval status projection is covered by a unit test, not a hosted approval flow. |
| WebSocket origins | Same-origin and configured-origin upgrades returned `101`; an unlisted origin returned `403` on both control and data. | Same results. Removing the allowed origin with Spot device policy returned `403` for new connections; an established control connection closing on revocation is covered by a unit test. |

The live Spot commands used an explicit `-S unix://...` endpoint for local mutations. A Tailscale mutation through the anonymous loopback listener returned `forbidden: method requires a local socket`. The Spot development toolchain is Go 1.27.4 for the embedded `tailscale.com v1.106.7` dependency. The [CLI diff transcript](network-cli-diff.md) records the matching cases and remaining differences; exact text parity is not established.
