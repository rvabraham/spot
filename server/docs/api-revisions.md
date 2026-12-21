# Rex server API revisions 32–57

This is a compatibility inventory, not a proposal to change Spot's API. Rex
Stable 1.0.1 advertises 0–31; the Preview channel served 1.1.0-preview.1,
advertising 0–57, at the time of the comparison.

## Evidence

| Rex build | Max revision | Artifact |
| --- | ---: | --- |
| 1.0.1 | 31 | [Stable Linux amd64](https://blob.superlogical.com/api/releases/rex/stable), commit `fd6318a2a8b1aeb29f554dc25d55aaaa8febbdb0` |
| 1.0.2-preview.1 | 37 | [Preview RPM](https://pkgs.superlogical.com/rex/rpm/preview/x86_64/rex-1.0.2~preview.1-1.x86_64.rpm), commit `e4ea8225448e191c2a6bbff3a17cef3fc124c5f0` |
| 1.0.2-preview.2 | 37 | [Preview RPM](https://pkgs.superlogical.com/rex/rpm/preview/x86_64/rex-1.0.2~preview.2-1.x86_64.rpm), commit `08104eed97bddbe4dc9adcede1af02a925456d6f` |
| 1.0.2-preview.3 | 41 | [Preview RPM](https://pkgs.superlogical.com/rex/rpm/preview/x86_64/rex-1.0.2~preview.3-1.x86_64.rpm), commit `b74a3a36ea94fa14b30a6891bec2f6f7016a647d` |
| 1.1.0-preview.1 | 57 | [Pinned Preview Linux amd64](https://blob.superlogical.com/download/rex/preview/02a71f8d80f447056db11c4e078819b9c95f2077/rex-linux-amd64.tar.gz), commit `02a71f8d80f447056db11c4e078819b9c95f2077` |

The [official changelog](https://www.superlogical.com/rex/changelog) describes
release behavior, not a per-revision protocol history. I ran the five binaries
as servers and compared their live `GET /api/help` documents. The four distinct
maxima bracket changes that have no observed wire gate. I separately swept
WebSocket negotiation and control requests: the latest Preview accepts each
exact revision 31–57; Stable accepts 31 and refuses each exact revision 32–57
with close code 1008. An exact revision means both bounds are set, not just
the maximum. With only a maximum of 57, Stable instead negotiates 31.

Both releases use `/api/control`, subprotocol `rex.control.v1`, the
`hello`/`welcome` exchange, and the 1,048,576-byte control message limit.
The Preview welcome reports `api_server_revision: 57` and the negotiated
`api_revision` separately. It adds `features: ["device_policy"]` even when
negotiating 31 (and 0); this was also observed on 1.0.2-preview.3, but not on
the 37 builds. It is not safe to gate that feature flag on the negotiated
number alone.

## Exact boundaries observed in live control requests

An **unresolved** entry means the evidence does not isolate the change for
that individual number. It does not mean the revision was a no-op. Fields
and behavior evidenced only by releases are listed separately below.

| Revision | Observed boundary |
| ---: | --- |
| 32 | Unresolved; see 32–37 release diff. |
| 33 | Unresolved; see 32–37 release diff. |
| 34 | Unresolved; see 32–37 release diff. |
| 35 | `com.superlogical.terminal.input` method gate. Request `parts[]` carries exactly one of `text`, `paste`, or `key` per part. All parts are sent in one write; response `bytes_written`. The 37 and 57 servers refused it at 34 and reached session lookup at 35. |
| 36 | Unresolved; see 32–37 release diff. |
| 37 | Unresolved individually; first archived build tested above Stable. |
| 38 | Unresolved; see 38–41 release diff. |
| 39 | Unresolved; see 38–41 release diff. |
| 40 | `com.superlogical.audio.status` method gate. The 41 and 57 servers refused it at 39 and reached session lookup at 40. The schema lists microphone and speaker flavors and a response with `backend`, `device`, `flavor`, `listening`, `playing`, `problems`, `ready`, and `source`. |
| 41 | Unresolved individually; first tested build advertising `device_policy` in the welcome and documenting it in status. |
| 42 | Unresolved; see 42–57 release diff. |
| 43 | Unresolved; see 42–57 release diff. |
| 44 | `server.plugin_restart` method gate. The 57 server returned `revision_too_low`/400 through 43 and the local-socket restriction (403) at 44. Schema: `{name}` → `{}`, returning once restart starts; documents `plugins_changed` events and `plugin_not_found`, `plugin_disabled`, and `plugins_not_running` errors. Successful restart and event delivery were not exercised. |
| 45 | Unresolved; see 42–57 release diff. |
| 46 | Unresolved; see 42–57 release diff. |
| 47 | Preview began returning `block_creator.list.creators[].flavors[].ui` for applicable built-in flavors at 47; omitted at 46. The schema describes an ordered list of UI kinds, including `terminal`. |
| 48 | Unresolved; see 42–57 release diff. |
| 49 | Method gates for `com.superlogical.fs.drag` and `com.superlogical.terminal.drop`. Both reached session lookup at 49 and returned `revision_too_low` at 48. The live creator list also began emitting flavor-level `drag` and `drop` on applicable built-ins at 49. |
| 50 | Unresolved; see 42–57 release diff. |
| 51 | Unresolved; see 42–57 release diff. |
| 52 | `com.superlogical.fs.drop` method gate. At 31, Preview's `revision_too_low` response explicitly named 52 as the minimum. |
| 53 | Unresolved; see 42–57 release diff. |
| 54 | Unresolved; see 42–57 release diff. |
| 55 | Unresolved; see 42–57 release diff. |
| 56 | Unresolved; see 42–57 release diff. |
| 57 | Unresolved individually; latest tested Preview maximum. |

Preview reports method gates as response errors with code
`revision_too_low` and status 400. The error gives the method's minimum, the
selected revision, and the server range. For example, a connection at 43
receives `method "server.plugin_restart" needs API revision 44, but this
connection uses revision 43 (the server supports 0 to 57)`. This is distinct
from a connection-level close for a non-overlapping range. The exact table
above lists the gates found by submitting the published API method names
and block-method invocation names on a revision-31 connection. This does
not discover gates conditional on valid state, input, or another transport.

## Release-bracketed schema and behavior changes

### Stable 31 → Preview 37 (32–37)

- `block.close`, `session.close_window`, and `session.destroy`: the
  documented input replaces boolean `undoable` with integer
  `undoable_for_secs`. Default or zero means close immediately; maximum
  retention is 600 seconds. The help diff alone does not establish when
  old clients stop being able to use `undoable`.
- `com.superlogical.terminal.format` adds `area`: optional
  `from`/`to` boundaries (either `"cursor"` or `{tag,x,y}`), plus
  `rectangle`. Both boundaries are inclusive. With no area, the whole
  scrollback and live screen remain the documented behavior.
- `server.tailscale.enable` adds input `outbound`. Output adds
  `tailscale.outbound` to status/disable/enable/login/logout/rename and
  `session.bootstrap.server_status`.
- Block and target descriptors gain `layer_id`: the block in
  `session.describe_block`, blocks in `session.list_blocks`, targets in
  `target.complete`, and targets and candidates in `target.resolve`.
- The terminal gains atomic `input` at the confirmed revision 35 gate.

### Preview 37 → Preview 41 (38–41)

- `server.status` and `session.bootstrap.server_status` document
  `device_policy`. The 41 hello response advertises the capability for all
  negotiated revisions tested. On an unmanaged Linux fixture the status
  probe did not return a populated policy object.
- `com.superlogical.audio.status` is newly documented, with the confirmed
  revision 40 gate. Audio capture/playback itself was not tested.

### Preview 41 → Preview 57 (42–57)

- `server.status` and `session.bootstrap.server_status` describe
  `plugins[]` (`name`, `version`, `pid`, `creators`, `availability`,
  `last_error`, `restarts`, `update_pending`), `plugins_generation`, and
  `network_plugins[]` (`network`, `state`, `address`, `addresses`,
  `auth_url`, `error`). The policy object gains `network_plugins`.
  The changelog describes network helpers and live policy reload; their
  event and disconnection behavior was not attributed to exact revisions.
- `block_creator.list` documents `generation`, creator-level
  `availability` and `plugin`, and flavor-level `ui`, `drag`, and
  `drop`. The schema associates `generation` with
  `block_creators_changed`, and omits it when zero. The `ui` and drag/drop
  boundaries above were observed on a server with only built-in creators.
- Block descriptors add `availability`, `drag`, `drop`, `host`,
  and `ui` in `session.describe_block` and `session.list_blocks`.
  The same fields appear in the nested block records of
  `session.view`, `session.attach.view`, and the selected/attached views
  in `session.bootstrap`. The live creator-list boundaries do not prove
  that the same gates apply to these session outputs.
- `session.new_block` adds nullable `host`, a host-record ID; the new
  block is placed in the session but runs on the named host. The help diff
  does not identify its exact introduction revision.
- `data.connect` adds optional decimal-string `channel_nonce` (1 through
  18446744073709551615). Omit it for a server-selected nonce. This is an
  RPC input change; binary data frame compatibility was not exercised.
- `com.superlogical.fs.drag` accepts `at: {x,y}` and returns `items[]`.
  Both drop methods accept `items[]` and optional `at: {x,y}`, and
  return `send[]` entries with `item` and `ref`. Item fields are
  `kind`, `name`, `mime`, `size`, `path`, `data`, `ref`; the
  schema says to send the path hint only to a target on the source's host.

## Reproducing the checks

Run each Rex version with a separate state directory and loopback port:

```sh
rex server run --listen http://127.0.0.1:8922 --allow-anonymous --state-dir "$isolated_state"
curl -fsS http://127.0.0.1:8922/api/help > preview.json
```

Use the method name as the key when comparing `methods[].input_schema` and
`methods[].output_schema`. For block methods, use `block_types[].creator`
and `methods[].invoke.method`; compare `args_schema` and `output_schema`.
Open one connection per revision to the control path, with subprotocol
`rex.control.v1`. For example, send the following two text frames in order,
waiting for the welcome before sending the request:

```json
{"type":"hello","api_revision":43,"api_min_revision":43}
{"type":"request","id":"probe","method":"server.plugin_restart","payload":{"name":"nonexistent-fixture"}}
```

Repeat at 44. Use `block_creator.list` and compare flavor fields at 46/47
and 48/49. For the schema and negotiation checks, do not use an existing
server or put an anonymous listener on a non-loopback address. This
inventory does not fully attribute the intermediate revisions, event
payloads, or data-plane behaviors. Do not use the unassigned rows as
evidence that those revisions were wire-compatible.
