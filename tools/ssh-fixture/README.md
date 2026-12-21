# Private SSH fixture

`go test ./...` covers key and password authentication, exec, shell, and both forwarding types.
`go build .` builds the fixture. Its stdin accepts one JSON object with `User`, `Password`, and optional `AuthorizedKey`, `UnixTarget`, and `TCPPort`. It prints its loopback address and fresh host-key fingerprint as JSON.
Only use disposable credentials: authenticated users can run commands as the fixture process's OS user. Forwarding is limited to explicitly configured targets.
