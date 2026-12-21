# Private SSH fixture

`go test ./...` covers key, password and keyboard-interactive authentication, exec, shell, and both forwarding types.
`go build .` builds the fixture. Its stdin accepts one JSON object with `User`, `Password`, and optional `AuthorizedKey`, `UnixTarget`, and `TCPPort`. It prints its loopback address and fresh host-key fingerprint as JSON.
Only use disposable credentials: authenticated users can run commands as the fixture process's OS user. Forwarding is limited to explicitly configured targets.

For keyboard-interactive only, omit `Password` and send:

```json
{"User":"fixture","KeyboardInteractive":{"Name":"Fixture sign-in","Instruction":"First line\nSecond line","Prompts":[{"Text":"Label: ","Echo":true,"Answer":"test"},{"Text":"Code: ","Echo":false,"Answer":"123456"}],"Outcome":"accept"}}
```

`Outcome` defaults to `accept` (all answers must match). `reject` denies even correct answers; `disconnect` closes the socket after receiving the answers.

Standard error records the client version at the start of authentication and each authentication method and result in order. Match lines by `peer` to distinguish simultaneous connections. No answers, passwords or key material are logged.
