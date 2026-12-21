# Server and CLI

From `server/`: `go test ./...` or `go build ./cmd/spot`. For terminal snapshots, install compatible libghostty-vt and build with `-tags ghostty`.
The [parity harnesses](../tools/parity/) use [vendored input data](../tools/parity/vendor/) and private sockets.
