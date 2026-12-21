# Rex API revisions 32–57

Spot still advertises 0–31. Rex Stable 1.0.1 refused exact revisions 32–57
with WebSocket code 1008; Preview 1.1.0-preview.1 accepted each. The intermediate
builds 1.0.2-preview.1/.2/.3 advertised maxima 37/37/41.

| Revision | Observed boundary |
| ---: | --- |
| 35 | `com.superlogical.terminal.input` accepts ordered text/paste/key parts. |
| 40 | `com.superlogical.audio.status` becomes callable. |
| 44 | `server.plugin_restart` passes the revision check; the test then reached the local-socket restriction. |
| 47 | Applicable `block_creator.list` flavors start emitting `ui`. |
| 49 | `com.superlogical.fs.drag` and `com.superlogical.terminal.drop` pass the revision check; applicable creator flavors emit `drag` and `drop`. |
| 52 | `com.superlogical.fs.drop` advertises minimum revision 52. |

The verified `GET /api/help` diffs bracket, but do not individually date,
other fields: by 37, `undoable_for_secs`, terminal `format.area`,
`tailscale.outbound` and `layer_id`; by 41, `device_policy`; by 57,
plugin/network/host metadata and `data.connect.channel_nonce`. Preview
advertises the device-policy feature even when negotiating 31. Help diffs and
method-gate probes do not establish successful event payloads or binary
data-plane behavior; the session/block probes did not reach valid targets.

To reproduce, connect to `/api/control` using `rex.control.v1`, set both
`api_revision` and `api_min_revision` in `hello`, then compare the welcome
and the method response at either side of the boundary.
