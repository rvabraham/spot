# Rex Tailscale and pairing observations

## Reference and architecture

Tested Linux amd64 archives from the [official installer](https://www.superlogical.com/rex/docs/linux/installation.md), verifying each release manifest's SHA-256 before extracting:

| Channel | Version | Build commit | Architecture |
| --- | --- | --- | --- |
| Stable | 1.0.1 (API 31) | `fd6318a2a8b1aeb29f554dc25d55aaaa8febbdb0` | tsnet in `rex` |
| Preview | 1.1.0-preview.1 (API 57) | `02a71f8d80f447056db11c4e078819b9c95f2077` | `rex-net-tailscale` and `rex-net-pair` helpers beside `rex` |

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

The [device policy](https://www.superlogical.com/rex/docs/server/device-policy.md) distinguishes `allow_remote_access` (blocks all remote features), `allow_tailscale`, `allow_pairing`, and `websocket_origins`; an origin-pattern policy compares the configured pattern literally, case-insensitively. On Linux the Rex policy file is `/etc/rex/device-policy.jsonc`. The preview changelog reports live enforcement, including closing newly forbidden listeners and WebSocket connections.

## Account and Headscale

Tailscale's public signup screen offered Google, Microsoft, GitHub, Apple and OIDC, with no standalone passkey signup. [Tailscale's passkey documentation](https://tailscale.com/docs/integrations/identity/passkeys) requires an existing tailnet invitation for a new passkey identity. GitHub's create-account path stopped at **Verification Required**, citing unusual device/network activity. No account or personal identity was used. The screenshot is outside the repository at `~/.local/share/rex-parity/lab/github-verification.png`.

Headscale v0.29.8 ran locally at `127.0.0.1:18644` (`/health` returned `{"status":"pass"}`). Both Rex builds enrolled distinct nodes using separate one-time keys. After enrollment both reported that the control server did not issue HTTPS certificates, disabled the listener, and left the local server running. That result did not exercise successful HTTPS, a second-node Rex connection, or a tailnet QR scan. The diagnostic recommends `dns.certificates` and `dns.challenge.provider`; the upstream v0.29.8 example does not provide those settings.
