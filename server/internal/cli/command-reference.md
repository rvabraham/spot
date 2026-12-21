# Installed CLI help

## spot

```text
The multiplexer for all work.

Usage:
  spot [command] [flags]

Common commands:
  new           Create a session
  ls, list      List sessions
  run           Run a command in a new block
  split         Split the focused block
  do            Perform an action or run a Lua script
  send          Send input to a terminal
  send-key      Send key presses to a terminal
  capture       Print a terminal's screen and scrollback
  kill          Kill sessions
  open          Open URLs and files on the Spot client's machine
  cp            Copy files to or from a server
  forward, fwd  Forward TCP ports and Unix sockets

Layout:
  focus   Focus a block or window
  zoom    Zoom a block to fill its window
  move    Move a block next to another
  swap    Swap two blocks
  resize  Resize a block

Resources:
  session  Manage sessions
  window   Manage windows
  block    Manage blocks
  client   Manage clients

Automation:
  events   Stream server events
  wait     Wait for a block, window, or session to end
  api      Inspect and call the server API
  actions  List the actions a client or the server offers

Server:
  server        Manage the Spot server
  config        Work with Spot's config file
  keymap        Show what each key does
  login-server  Run the multi-account login server
  hosts         List and change the hosts you connect to
  whoami        Show your identity, server, and Spot location

Other:
  completion  Generate shell completion
  terminfo    Set up and report Spot's terminal type
  skill       Set up agents to use Spot
  help        Help about any command
  version     Print version information

Options:
      --autostart         start a missing local server (default true)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -h, --help              help for spot
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot new

```text
Create a session with one window that holds one terminal, and print the session's ID.

The terminal runs your shell, or COMMAND if one is given after --. COMMAND runs through your login shell's environment but not its interactive configuration. Use --interactive to read that configuration too, --shell to pick another shell, or --shell=none to start COMMAND directly.

Examples:
  spot new
  spot new work
  spot new build --cwd ~/src/app -- make

Usage:
  spot new [LABEL] [-- COMMAND...] [flags]

Options:
  -c, --cwd DIR       start the terminal in directory DIR
      --keep-open     keep the terminal open after its command exits
      --shell SHELL   run COMMAND through SHELL's login environment (none starts it directly)
      --interactive   also read the shell's interactive startup files, such as ~/.zshrc
      --env NAME      set NAME=VALUE, or copy NAME from this shell (repeatable, saved with the terminal, not for secrets)
      --window LABEL  label the first window LABEL
      --json          output the created session as JSON
  -h, --help          help for new

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot ls

```text
List sessions

Usage:
  spot ls [flags]

Options:
      --json   output sessions as JSON
  -q, --quiet  print IDs only, one per line
      --short  show short IDs (--short=false shows full IDs) (default true)
  -h, --help   help for ls

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot run

```text
Run a command in a new terminal block.

A COMMAND runs through your login shell's environment but not its interactive
configuration. Use --interactive to read that configuration too, --shell to
pick another shell, or --shell=none to start COMMAND directly.

By default, Spot places the block in a new window. Use --split to place it beside
an existing block. Use --focus=false to preserve the active window. With --wait,
Spot writes the creation result, then waits and returns the terminal child's exit
status, even when it matches one Spot uses for its own errors, such as 2 for a bad
command line. A bad command line stops Spot before it writes the creation result.

Examples:
  spot run -- htop
  spot run --wait -- go test ./...
  spot run --split=below --ratio 30 -- tail -f app.log
  spot run -b editor --split=left -- lazygit
  spot run -s build -- make
  spot run --interactive -- opencode
  spot run --shell=none -- /opt/tool/bin/x

Usage:
  spot run [flags] -- COMMAND...

Options:
      --split DIRECTION  place the new block in DIRECTION relative to the anchor (right, left, above, or below)
      --ratio PCT        give the new block PCT percent of the split (default 50)
  -b, --block BLOCK      use BLOCK as the split anchor (defaults to focused)
  -s, --session SESSION  use session SESSION
  -w, --window WINDOW    use window WINDOW
  -c, --cwd DIR          start the terminal in directory DIR
      --keep-open        keep the terminal open after its command exits
      --shell SHELL      run COMMAND through SHELL's login environment (none starts it directly)
      --interactive      also read the shell's interactive startup files, such as ~/.zshrc
      --env NAME         set NAME=VALUE, or copy NAME from this shell (repeatable, saved with the terminal, not for secrets)
      --label TEXT       set the new block label to TEXT
      --focus            focus the new block (default true)
      --json             output the creation result as JSON
      --wait             wait and return the terminal child's exit status
  -h, --help             help for run

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot split

```text
Create a terminal block for a shell or command.

A COMMAND runs through your login shell's environment but not its interactive
configuration. Use --interactive to read that configuration too, --shell to
pick another shell, or --shell=none to start COMMAND directly.

By default, Spot splits the focused block and places the new block on its right.
Use -b BLOCK to select another anchor or --split to choose another direction.
Use --focus=false to preserve the current focus. With --wait, Spot writes the
creation result, then waits and returns the terminal child's exit status, even
when it matches one Spot uses for its own errors, such as 2 for a bad command
line. A bad command line stops Spot before it writes the creation result. Use spot
run to place the block in a new window.

Examples:
  spot split
  spot split --split=below
  spot split -b editor --split=left -- lazygit
  spot split --wait -- make
  spot split -- htop

Usage:
  spot split [flags] [-- COMMAND...]

Options:
      --split DIRECTION  place the new block in DIRECTION relative to the anchor (right, left, above, or below) (default right)
      --ratio PCT        give the new block PCT percent of the split (default 50)
  -b, --block BLOCK      use BLOCK as the split anchor (defaults to focused)
  -s, --session SESSION  use session SESSION
  -w, --window WINDOW    use window WINDOW
  -c, --cwd DIR          start the terminal in directory DIR
      --keep-open        keep the terminal open after its command exits
      --shell SHELL      run COMMAND through SHELL's login environment (none starts it directly)
      --interactive      also read the shell's interactive startup files, such as ~/.zshrc
      --env NAME         set NAME=VALUE, or copy NAME from this shell (repeatable, saved with the terminal, not for secrets)
      --label TEXT       set the new block label to TEXT
      --focus            focus the new block (default true)
      --json             output the creation result as JSON
      --wait             wait and return the terminal child's exit status
  -h, --help             help for split

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot do

```text
Perform an action or run a Lua script.

You can run

- a custom action defined using rex.action from your init.lua.

- an action provided by a client. These will contain a dot. Use the -C flag (or
  SPOT_CLIENT) to target the specific client.

- a block action or method. These will start with a block creator's name such as
  com.superlogical.terminal.reset. Run "spot actions" to list them.

- a lua script by providing its path. (Or use - to read the script from stdin,
  or -e to provide code directly.)

Lua scripting is extremely powerful. See the documentation at
https://www.superlogical.com/rex/docs/automate/lua-scripts for what is possible.

You can provide arguments to actions and scripts. Arguments are KEY=VALUE pairs
typed against the action's schema. Use --args to pass a JSON object instead, or
@FILE to read one, or - for stdin. A script reads its arguments from rex.args.
Scripts have no schema, so each value's type comes from how it is written: n=2
is a number and name=x is a string.

Examples:
  spot do dev_layout branch=main
  spot -C studio do pane.split direction=right
  spot do com.superlogical.terminal.reset
  spot -C studio do client.tab.goto index=2 --json
  spot do ./layout.lua branch=main
  spot do - < script.lua
  spot do -e 'return rex.call("session.list")' --json
  spot do notify.lua --args '{"title":"done"}'
  spot do watch.lua --all --for 10m
  spot do ~/.config/spot/init.lua --action dev_layout branch=main

Usage:
  spot do (ACTION | SCRIPT | -e CODE) [KEY=VALUE...] [flags]

Options:
      --args JSON        pass the arguments as a JSON object (@FILE, or - for stdin)
  -s, --session SESSION  use session SESSION
  -b, --block BLOCK      apply the action to BLOCK (default: the focused block)
      --origin ORIGIN    report the origin as ORIGIN: key, palette, api, or cli (default cli)
  -e, --eval CODE        run CODE as a Lua script
  -a, --action NAME      run the action NAME that the script defines
      --all              listen for events from every session
      --for DURATION     stop listening for events after DURATION
      --fail-fast        exit at the first rex.on handler that fails
      --json             print the result as JSON
  -h, --help             help for do

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot send

```text
Send input to a terminal.

TEXT is sent exactly as given, with no newline added. Use spot send-key enter to
press Enter afterward. If TEXT is omitted, Spot sends what it reads from stdin.

If --block is omitted, Spot uses SPOT_BLOCK if it names a live block. Otherwise,
it uses the focused block of the default window.

Examples:
  spot send 'make test'
  spot send -b logs $'\003'
  printf 'y\n' | spot send
  spot send -s build -w 2 'ls'

Usage:
  spot send [TEXT] [flags]

Options:
  -b, --block BLOCK      send to block BLOCK
  -s, --session SESSION  use session SESSION
  -w, --window WINDOW    use window WINDOW
  -h, --help             help for send

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot send-key

```text
Send key presses to a terminal

Each KEY uses Spot's key binding syntax. Join modifiers with +, as in ctrl+c or
shift+left. A bracketed name such as [Slash] selects a physical key. By default,
Spot sends a press followed by a release for each key. Use --action to send one
action instead.

Spot interprets printable keys using a US keyboard layout because send-key does
not receive physical keyboard input. The generated text and physical key may
differ on other layouts. Use spot send when exact text matters.

Examples:
  spot send-key enter
  spot send-key ctrl+c
  spot send 'make test' && spot send-key enter
  spot send-key -b logs ctrl+c
  spot send-key shift+left shift+left
  spot send-key --action release ctrl+[KeyQ]

Usage:
  spot send-key KEY... [flags]

Options:
  -b, --block BLOCK      send to block BLOCK
  -s, --session SESSION  use session SESSION
  -w, --window WINDOW    use window WINDOW
      --action ACTION    send one ACTION for each key: press, release, or repeat
  -h, --help             help for send-key

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot capture

```text
Print the screen and scrollback of a terminal block.

When --block is omitted, Spot uses SPOT_BLOCK if it names a live block. Otherwise,
it uses the focused block of the default window. Text is the default format.
HTML preserves rendered styling. VT preserves terminal control sequences. Output
always ends with a newline.

A terminal keeps about 64 MiB of scrollback. That is roughly 100,000 lines of
plain text at 80 columns, and fewer in a wider terminal or with styled output.
Once the limit is reached, the oldest lines are dropped.

Examples:
  spot capture
  spot capture -b logs --trim > screen.txt
  spot capture --format=html > screen.html
  spot capture -s build -w 2

Usage:
  spot capture [flags]

Options:
  -b, --block BLOCK      select block BLOCK
  -s, --session SESSION  use session SESSION
  -w, --window WINDOW    use window WINDOW
      --format FORMAT    output FORMAT: text, html, or vt (default text)
      --trim             remove trailing blank lines
      --unwrap           join soft-wrapped lines
  -h, --help             help for capture

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot kill

```text
End sessions and every program running in them.

SESSION is a session's label, ID, or ID suffix. Spot finds every session before it ends any of them, so a mistyped name changes nothing.

Examples:
  spot kill work
  spot kill build logs

Usage:
  spot kill SESSION... [flags]

Options:
  -h, --help  help for kill

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot open

```text
Open URLs and files on the computer where the Spot client is running.

Each argument is a URL or the path of a file on this machine. A URL opens in
the app that the other computer uses for it, such as its browser. A file is
downloaded there through the terminal and opened in its default app.

  spot open https://example.com/login
  spot open report.pdf ../notes.md

A link to localhost is forwarded first, so it still reaches this machine when
the other computer opens it. You can therefore use spot open as $BROWSER for a
tool that signs in through a page on a local port. Some tools expect $BROWSER
to be the name of one program, with no arguments. For those, spot is also
installed as spot-open, which does the same as spot open:

  export BROWSER=spot-open

An argument that names a file here is a file. Anything else that starts with
a scheme, such as https: or mailto:, is a URL.

The app that opens them is, in order: the client --client or SPOT_CLIENT
names, the client that owns the block spot open runs in, the client that owns
the focused block of the default window, or the only app connected to the
server. With several apps connected and none of those to choose by, name one
with --client. Pass -v to see which app was used and why.

A Spot terminal sets BROWSER to spot-open for the programs it starts, unless
BROWSER is already set. To have terminals leave BROWSER alone, set
SPOT_BROWSER=off in the server's environment.

Usage:
  spot open URL|FILE... [flags]

Options:
  -h, --help  help for open

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot cp

```text
Copy files and directories between this machine and a server.

A path on the server starts with a colon, and the server is the one --server
names, or the default one:

  spot cp report.pdf :docs/
  spot -S build cp ':out/*.tar.gz' .

A known host's label can stand before the colon instead, as in scp:

  spot cp -r ./site web:/var/www/

Exactly one side is on the server: either every source, or the destination.
A path on the server is relative to the home directory there unless it is
absolute, and a leading ~ is the home directory too. On a Windows server,
:/C:/data is C:\data, as in the URL file:///C:/data, and :\data is data at
the top of the drive that holds the home directory. Quote a pattern meant
for the server so that the shell leaves it alone. Patterns use *, ? and
[...], and a directory needs -r.

The destination follows cp's rules. If it is a directory, the sources go
inside it. Otherwise there must be one source, which takes that name. A file
replaces a file. A directory that is already there is merged into, and files
in it that were not sent are left alone. A file where a directory is, or the
reverse, stops the copy before anything changes.

Nothing appears at the destination until the whole copy has arrived, so a
copy that fails or is interrupted leaves the destination as it was.
Permissions and modification times are kept. Ownership is not. A source
that is a symbolic link is followed, and links inside a directory are copied
as links. Devices, FIFOs and sockets inside a directory are skipped, and
one named as a source is an error.

The copy runs through an fs block that spot cp creates on the server and
closes when it is done. A server started with --no-fs does not offer one.

Usage:
  spot cp [-r] SOURCE... DEST [flags]

Options:
  -r, --recursive        copy directories and everything in them
      --progress         show how far the copy has got, on standard error
  -s, --session SESSION  keep the copy's block in session SESSION
  -h, --help             help for cp

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot forward

```text
Forward TCP ports and Unix sockets

Usage:
  spot forward [command] [flags]

Commands:
  new        Forward ports and sockets until interrupted
  open       Forward a local port to a server-side target and open it
  share      Forward a server port to a target on this machine's side
  ssh-agent  Forward this machine's SSH agent to a session's terminals
  ls, list   List forwards
  close      Close forwards

Options:
  -h, --help  help for forward

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot forward new

```text
Forward TCP connections and Unix sockets through a Spot server, like ssh -L and
ssh -R.

-L (a port here, a target the server can reach)
[bind_address:]port:host:hostport listens on this machine on <port>, and
connects each local connection to <host>:<hostport> from the server.

-R (a port on the server, a target this machine can reach)
[bind_address:]port:host:hostport listens on the server on <port>, and connects
each remote connection to <host>:<hostport> from this machine.

The bind address defaults to 127.0.0.1. Use * for every interface. Port 0 picks
a free port. Give -L and -R as many times as you like to create multiple
forwards. They will all be managed by this process and have the same lifetime.

Either end of a forward can be a Unix socket in place of a port. A part with a
slash in it is the path of a socket:

  -L /tmp/docker.sock:/var/run/docker.sock   a socket here to a socket there
  -L 8080:/run/app.sock                      a port here to a socket there
  -R '~/agent.sock':$SSH_AUTH_SOCK           a socket there to a socket here
  -R /run/app.sock:localhost:3000            a socket there to a port here

Each forward is a tunnel block in the session chosen with --session, or the
default session. spot forward new runs in the foreground until interrupted,
then closes its blocks. It prints nothing while it works unless -v is given.

When the connection to the server drops, spot forward new reconnects and carries
on with the same blocks. TCP connections that were open when it dropped are
reset.

A forward whose block is closed, for example with spot forward close, stops.
spot forward new exits once it has no forwards left. If the session is
destroyed, it exits with status 3, as for a session that does not exist.

A spot forward new that is killed leaves its forwards' blocks behind. Setting
up the same forward again from this machine takes over its block instead of
making a new one, so running the same command again works. A -R forward on
port 0 always gets a new port. A socket on the server is recognized by its
path as you typed it, so type it the same way. Blocks that a client on another
machine may still come back for are left alone.


Unix sockets:

A path on this machine may be relative, and a leading ~/ is your home
directory here. A path on the server must be absolute or start with ~/, which
is the home directory of the account the server runs as. Quote a server path
that starts with ~/ when it comes first, as in the -R example: your shell
expands an unquoted ~ at the start of an argument to your home directory on
this machine. A path cannot contain a colon.

A socket that a forward listens on is created so that only its owner can
connect, with any missing directories above it, and is removed when the
forward closes. If the path already holds a socket that nothing listens on,
which a killed program leaves behind, the forward replaces it. A socket that is
in use, or any other file, is left alone and the forward fails. The socket a
forward connects to need not exist until a connection is made.

Unix sockets are not supported on a machine that runs Windows, whichever end
of the forward it is. A Windows machine can still hold the TCP end.


Usage:
  spot forward new (-L|-R) ([bind_address:]port|socket):(host:hostport|socket)... [flags]

Options:
  -L, --local stringArray   listen here on port or socket and connect to host:hostport or socket from the server
  -R, --remote stringArray  listen on the server on port or socket and connect to host:hostport or socket from here
  -s, --session SESSION     keep the forwards' blocks in session SESSION
  -h, --help                help for new

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot forward open

```text
Forward a port on this machine to a target that the server can reach, and
open it. This is spot forward new -L for the common case of one forward.

The target is a URL, such as http://localhost:8080/app or postgres://db/app,
or host:port, or a port, which means that port on the server's localhost. A
target without a scheme is taken to be http. A URL without a port uses the
usual port for its scheme, if known.

The target can also be a terminal block, given by its ID or label, as spot
block ls shows them. The forward then goes to the port that a program in the
terminal is listening on, such as a development server started there, and is
opened as http. If the terminal's programs listen on several ports,
spot forward open lists them and forwards none. An argument that reads as a
URL, host:port or port is always taken as one, so name a block whose label
reads that way by its ID. The server finds the ports of programs that are
still attached to the terminal, so it does not find a daemon's.

The forward listens on --bind and --port, by default 127.0.0.1 and a free
port. Once it listens, spot forward open prints the target's URL with its host
and port changed to where the forward listens, and opens that URL. An http or
https URL goes to $BROWSER if it is set: a list of commands separated by
colons, in which %s stands for the URL. Any other URL, or one $BROWSER cannot
open, goes to the system's handler for its scheme. With --url-only, it is
only printed.

A browser sends its requests to localhost and the forward's port, and does not
use the target's own name. A site that checks the Host header, or that serves
https with a certificate for its own name, may not work through the forward.

The forward's block is kept in the session chosen with --session, or the
default session. For a terminal block it is kept in the terminal's session,
and --session says which session to look for the terminal in.

spot forward open runs in the foreground like spot forward new, until it is
interrupted or the forward is closed with spot forward close.

Usage:
  spot forward open [flags] (URL | [host:]port | BLOCK)

Options:
  -b, --bind ADDRESS     listen on ADDRESS (* means every interface) (default 127.0.0.1)
  -p, --port PORT        listen on PORT (0 picks a free port)
  -s, --session SESSION  keep the forward's block in session SESSION
      --url-only         print the URL without opening it
  -h, --help             help for open

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot forward share

```text
Forward a port on the server to a target that this machine can reach. This is
spot forward new -R for the common case of one forward.

The target is a URL, such as http://localhost:3000, or host:port, or a port,
which means that port on this machine's localhost. URLs without a port are
read as for spot forward open.

The forward listens on the server on --bind and --port, by default 127.0.0.1
and a free port. Use --bind '*' to let other machines connect to it. Once it
listens, spot forward share prints where: the target's URL with its host and
port changed, if the target is a URL, or else host:port. With --bind '*' the
host is the server's, as spot reached it.

Clients send their requests to the server's address, and do not use the
target's own name. A site that checks the Host header, or that serves https
with a certificate for its own name, may not work through the forward.

spot forward share runs in the foreground like spot forward new, until it is
interrupted or the forward is closed with spot forward close.

Usage:
  spot forward share [flags] (URL | [host:]port)

Options:
  -b, --bind ADDRESS     listen on ADDRESS (* means every interface) (default 127.0.0.1)
  -p, --port PORT        listen on PORT (0 picks a free port)
  -s, --session SESSION  keep the forward's block in session SESSION
  -h, --help             help for share

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot forward ssh-agent

```text
Forward this machine's SSH agent to the terminals in a session, so that ssh
and git there can use your keys without the keys leaving this machine. It is
like ssh -A.

Every Spot terminal has an SSH_AUTH_SOCK of its own. While spot forward
ssh-agent runs, that socket leads to your agent in every terminal in the
session, including terminals that were already open. You do not need to
restart a shell or set anything in it. When the command stops, the terminals
go back to the agent of the machine the server runs on, if it has one.

The agent forwarded is the one SSH_AUTH_SOCK names where you run the command.
Use --agent to forward another socket, such as gpg-agent's ssh socket.

The forward is a tunnel block in the session chosen with --session, or the
default session, and only that session's terminals use it. A terminal in a
window that is moved to another session uses that session's agent from then
on. spot forward ls lists the forward, and spot forward close stops it.

spot forward ssh-agent runs in the foreground like spot forward new, until it is
interrupted. If it is killed, programs in the session find an agent that does
not answer until you run it again, which takes the forward over, or close it
with spot forward close. A session has one forwarded agent at a time, and the
newest wins: a second spot forward ssh-agent, from this machine or another,
replaces the first, which stops.

Anyone who can act as the account the server runs as can use your agent while
the forward is up, as with ssh -A. They cannot read your keys.

A shell profile that sets SSH_AUTH_SOCK itself replaces the terminal's own,
and the forward does not reach that shell. Neither this machine nor the
server may run Windows.

Usage:
  spot forward ssh-agent [flags]

Options:
      --agent PATH       forward the agent listening on socket PATH instead of the one SSH_AUTH_SOCK names
  -s, --session SESSION  forward the agent to the terminals in session SESSION
  -h, --help             help for ssh-agent

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot forward ls

```text
List the forwards in a session.

STATE is active while the client carrying the forward is connected, away while
it is disconnected but may come back, and orphaned once nothing carries it, for
example after its spot forward new was killed. An orphaned forward that listens
on the server keeps its port or socket and ends every connection to it at once,
so spot forward ls warns about orphans. Close them with spot forward close.

DIRECTION shows where the forward listens and where it connects from:
client -> server is a -L forward, and server -> client is a -R one. LISTEN and
CONNECT each show an address and port, or the path of a Unix socket. A field
the client did not report shows -.

Usage:
  spot forward ls [flags]

Options:
  -s, --session SESSION  use session SESSION
  -A, --all              list forwards in every session
      --json             output forwards as JSON
  -q, --quiet            print IDs only, one per line
      --short            show short IDs (--short=false shows full IDs) (default true)
  -h, --help             help for ls

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot forward close

```text
Close forwards.

Provide the forwards' IDs as spot forward ls shows them. Close every orphaned
forward in the session with --orphaned, or every forward with --all.

Usage:
  spot forward close [FORWARD...] [flags]

Options:
  -s, --session SESSION  use session SESSION
      --orphaned         close every orphaned forward in the session
      --all              close every forward in the session
  -h, --help             help for close

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot focus

```text
Focus a block or window.

The directions left, right, up, and down move between blocks by position. Next
and prev move through the blocks in layout order. Focus stops at the edge of
the layout or the end of the order. Use --wrap to continue from the other side.

A target can be a block or window ID, label, or ID suffix. A positive integer
selects a window by its one-based position. If a target matches both a block
and a window, use a full ID to select the intended resource.

Examples:
  spot focus left
  spot focus left --wrap
  spot focus next --wrap
  spot focus 2
  spot focus logs
  spot focus -s build editor

Usage:
  spot focus TARGET|DIRECTION [flags]

Options:
  -s, --session SESSION  use session SESSION
  -w, --window WINDOW    use window WINDOW
      --wrap             continue from the other side at the edge
  -h, --help             help for focus

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot zoom

```text
Zoom a block to fill its window.

Zoom changes only how the block is displayed. It does not change the underlying
window layout. Without --on or --off, the command toggles the current zoom state.
Use --on or --off to set the state explicitly.

BLOCK may be passed as an argument or with --block. If BLOCK is omitted, Spot
uses SPOT_BLOCK when it identifies a live block. Otherwise, Spot uses the focused
block in the default window.

Examples:
  spot zoom
  spot zoom --off
  spot zoom -b logs --on

Usage:
  spot zoom [BLOCK] [flags]

Options:
  -b, --block BLOCK      select block BLOCK
  -s, --session SESSION  use session SESSION
  -w, --window WINDOW    use window WINDOW
      --on               enable zoom
      --off              disable zoom
  -h, --help             help for zoom

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot move

```text
Move a block next to an anchor block.

DIRECTION selects BLOCK's new position relative to ANCHOR. It must be right,
left, above, or below. The two blocks may be in different windows, but both
must be visible and belong to the same session.

If BLOCK is omitted, Spot uses SPOT_BLOCK when it identifies a visible block.
Otherwise, Spot uses the focused block in the default window. The --ratio flag
sets the percentage of the resulting split assigned to BLOCK. PCT must be
between 1 and 99.

If a block label is also a direction word, identify the block by its full block
ID or a hexadecimal ID suffix.

Examples:
  spot move below editor
  spot move logs right editor --ratio 30
  spot move c2a9f3 above 1bc2a9 -s work

Usage:
  spot move [BLOCK] DIRECTION ANCHOR [flags]

Options:
      --ratio PCT        give the moved block PCT percent of the split (default 50)
  -s, --session SESSION  use session SESSION
  -w, --window WINDOW    use window WINDOW
  -h, --help             help for move

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot swap

```text
Swap the layout positions of two visible blocks.

The blocks may be in different windows, but they must belong to the same
session. Spot resolves both block arguments before changing the layout. The
surrounding layout is unchanged.

Examples:
  spot swap editor logs
  spot swap c2a9f3 1bc2a9

Usage:
  spot swap BLOCK OTHER [flags]

Options:
  -s, --session SESSION  use session SESSION
  -w, --window WINDOW    use window WINDOW
  -h, --help             help for swap

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot resize

```text
Resize a block

Usage:
  spot resize [BLOCK] [flags]

Options:
  -h, --help  help for resize

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot session

```text
Manage sessions

Usage:
  spot session [command] [flags]

Commands:
  new       Create a session
  ls, list  List sessions
  inspect   Inspect a session
  rename    Rename a session
  move      Move a session
  kill      Kill sessions

Options:
  -h, --help  help for session

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot session new

```text
Create a session with one window that holds one terminal, and print the session's ID.

The terminal runs your shell, or COMMAND if one is given after --. COMMAND runs through your login shell's environment but not its interactive configuration. Use --interactive to read that configuration too, --shell to pick another shell, or --shell=none to start COMMAND directly.

Examples:
  spot new
  spot new work
  spot new build --cwd ~/src/app -- make

Usage:
  spot session new [LABEL] [-- COMMAND...] [flags]

Options:
  -c, --cwd DIR       start the terminal in directory DIR
      --keep-open     keep the terminal open after its command exits
      --shell SHELL   run COMMAND through SHELL's login environment (none starts it directly)
      --interactive   also read the shell's interactive startup files, such as ~/.zshrc
      --env NAME      set NAME=VALUE, or copy NAME from this shell (repeatable, saved with the terminal, not for secrets)
      --window LABEL  label the first window LABEL
      --json          output the created session as JSON
  -h, --help          help for new

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot session ls

```text
List sessions

Usage:
  spot session ls [flags]

Options:
      --json   output sessions as JSON
  -q, --quiet  print IDs only, one per line
      --short  show short IDs (--short=false shows full IDs) (default true)
  -h, --help   help for ls

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot session inspect

```text
Show a session and the clients attached to it.

If SESSION is omitted, Spot uses the session containing SPOT_BLOCK when available. Otherwise, it uses the session in SPOT_SESSION, or the only session if there is just one.

Usage:
  spot session inspect [SESSION] [flags]

Options:
      --json  output session information as JSON
  -h, --help  help for inspect

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot session rename

```text
Change a session's label to LABEL.

If SESSION is omitted, Spot uses the session containing SPOT_BLOCK when available. Otherwise, it uses the session in SPOT_SESSION, or the only session if there is just one.

Usage:
  spot session rename [SESSION] LABEL [flags]

Options:
  -h, --help  help for rename

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot session move

```text
Move a session to a new place in the session order.

The session order is the order that session ls prints. SESSION, --before, and
--after name a session by its label or ID, not by its position in the order.

Exactly one of --before, --after, or --index is required. Positions count from
one. An index past the end moves the session to the end. Moving a session to
where it already is does nothing and succeeds.

If SESSION is omitted, Spot uses the session containing SPOT_BLOCK when
available. Otherwise, it uses the session in SPOT_SESSION, or the only session if
there is just one.

Examples:
  spot session move logs --before work
  spot session move build --after logs
  spot session move --index 1
  spot session move build --index 99

Usage:
  spot session move [SESSION] (--before S | --after S | --index N) [flags]

Options:
      --before S  move immediately before session S
      --after S   move immediately after session S
      --index N   move to one-based position N
  -h, --help      help for move

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot session kill

```text
End sessions and every program running in them.

SESSION is a session's label, ID, or ID suffix. Spot finds every session before it ends any of them, so a mistyped name changes nothing.

Examples:
  spot kill work
  spot kill build logs

Usage:
  spot session kill SESSION... [flags]

Options:
  -h, --help  help for kill

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot window

```text
Manage windows

Usage:
  spot window [command] [flags]

Commands:
  new       Create a window
  ls, list  List windows
  inspect   Inspect a window
  focus     Focus a window
  move      Move a window
  rename    Rename a window
  close     Close windows

Options:
  -h, --help  help for window

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot window new

```text
Create a window in the selected session. The new window becomes active
by default. Use --focus=false to keep the active window and focused block
unchanged. If the session has no active window, the new window becomes active
even with --focus=false.

Examples:
  spot window new
  spot window new logs -- tail -f app.log
  spot window new logs --focus=false -- tail -f app.log
  spot window new -s build tests

Usage:
  spot window new [-s SESSION] [LABEL] [-- COMMAND...] [flags]

Options:
  -s, --session SESSION  use session SESSION
  -c, --cwd DIR          start the terminal in directory DIR
      --keep-open        keep the terminal open after its command exits
      --shell SHELL      run COMMAND through SHELL's login environment (none starts it directly)
      --interactive      also read the shell's interactive startup files, such as ~/.zshrc
      --env NAME         set NAME=VALUE, or copy NAME from this shell (repeatable, saved with the terminal, not for secrets)
      --focus            make the new window active (--focus=false leaves the current window active) (default true)
      --json             output the created window as JSON
  -h, --help             help for new

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot window ls

```text
List windows

Usage:
  spot window ls [flags]

Options:
  -s, --session SESSION  use session SESSION
  -A, --all              list windows in every session
      --json             output windows as JSON
  -q, --quiet            print IDs only, one per line
      --short            show short IDs (--short=false shows full IDs) (default true)
  -h, --help             help for ls

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot window inspect

```text
Show the details of a window.

If WINDOW is omitted, Spot uses the window containing SPOT_BLOCK when available. Otherwise, it uses the active window in the default session.

Usage:
  spot window inspect [WINDOW] [flags]

Options:
  -s, --session SESSION  use session SESSION
      --json             output window information as JSON
  -h, --help             help for inspect

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot window focus

```text
Focus a window by ID, label, position, or ID suffix.

If WINDOW is omitted, focus the window containing SPOT_BLOCK when available.
Otherwise, focus the active window in the default session. Use next or prev to
move through window order.

Usage:
  spot window focus [WINDOW|next|prev] [flags]

Options:
  -s, --session SESSION  use session SESSION
      --wrap             wrap next and prev at the ends
  -h, --help             help for focus

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot window move

```text
Move a window within its session's window order, or to another session.

Within a session, exactly one of --before, --after, or --index is required.
Window positions are numbered from one in the same order shown by window ls. An
index past the end moves the window to the end.

With --to, the window moves to SESSION. The window goes to the end of that
session unless --before, --after, or --index places it among the session's
windows. Add --focus to make it the active window there.

If WINDOW is omitted, Spot uses the window containing SPOT_BLOCK when available.
Otherwise, Spot uses the active window in the default session.

Examples:
  spot window move logs --before editor
  spot window move 3 --after 1
  spot window move --index 1
  spot window move -s work build --index 99
  spot window move logs --to ops
  spot window move -s work build --to ops --before deploy --focus

Usage:
  spot window move [WINDOW] (--before W | --after W | --index N | --to SESSION) [-s SESSION] [flags]

Options:
      --before W         move immediately before window W
      --after W          move immediately after window W
      --index N          move to one-based position N
      --to SESSION       move to SESSION, keeping the window's blocks running
      --focus            with --to, make the window active in its new session
  -s, --session SESSION  use session SESSION
  -h, --help             help for move

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot window rename

```text
Change a window's label to LABEL.

If WINDOW is omitted, Spot uses the window containing SPOT_BLOCK when available. Otherwise, it uses the active window in the default session.

Usage:
  spot window rename [WINDOW] LABEL [flags]

Options:
  -s, --session SESSION  use session SESSION
  -h, --help             help for rename

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot window close

```text
Close windows

Usage:
  spot window close WINDOW... [flags]

Options:
  -s, --session SESSION  use session SESSION
  -h, --help             help for close

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot block

```text
Manage blocks

Usage:
  spot block [command] [flags]

Commands:
  new       Create a block
  ls, list  List blocks
  inspect   Inspect a block
  focus     Focus a block
  types     List block types
  send      Send input to a terminal
  send-key  Send key presses to a terminal
  capture   Print a terminal's screen and scrollback
  zoom      Zoom a block to fill its window
  move      Move a block next to another
  swap      Swap two blocks
  stream    Stream block data
  call      Call a block method
  rename    Rename a block
  close     Close blocks

Options:
  -h, --help  help for block

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot block new

```text
Create a block

Usage:
  spot block new FLAVOR [flags]

Options:
  -h, --help  help for new

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot block ls

```text
List blocks

Usage:
  spot block ls [flags]

Options:
  -s, --session SESSION  use session SESSION
  -w, --window WINDOW    use window WINDOW
  -A, --all              list blocks in every session
      --json             output blocks as JSON
  -q, --quiet            print IDs only, one per line
      --short            show short IDs (--short=false shows full IDs) (default true)
  -h, --help             help for ls

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot block inspect

```text
Show the details of a block, including the methods it has.

If BLOCK is omitted, Spot uses SPOT_BLOCK if it names a live block. Otherwise, it uses the focused block of the default window.

Usage:
  spot block inspect [BLOCK] [flags]

Options:
  -s, --session SESSION  use session SESSION
  -w, --window WINDOW    use window WINDOW
      --json             output block information as JSON
  -h, --help             help for inspect

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot block focus

```text
Focus a block by ID, label, or ID suffix.

If BLOCK is omitted, focus the block named by SPOT_BLOCK when available.
Otherwise, focus the current block in the default window.

Usage:
  spot block focus [BLOCK] [flags]

Options:
  -s, --session SESSION  use session SESSION
  -w, --window WINDOW    use window WINDOW
  -h, --help             help for focus

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot block types

```text
List block types

Usage:
  spot block types [flags]

Options:
  -h, --help  help for types
      --json  output block types as JSON

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot block send

```text
Send input to a terminal.

TEXT is sent exactly as given, with no newline added. Use spot send-key enter to
press Enter afterward. If TEXT is omitted, Spot sends what it reads from stdin.

If --block is omitted, Spot uses SPOT_BLOCK if it names a live block. Otherwise,
it uses the focused block of the default window.

Examples:
  spot send 'make test'
  spot send -b logs $'\003'
  printf 'y\n' | spot send
  spot send -s build -w 2 'ls'

Usage:
  spot block send [TEXT] [flags]

Options:
  -b, --block BLOCK      send to block BLOCK
  -s, --session SESSION  use session SESSION
  -w, --window WINDOW    use window WINDOW
  -h, --help             help for send

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot block send-key

```text
Send key presses to a terminal

Each KEY uses Spot's key binding syntax. Join modifiers with +, as in ctrl+c or
shift+left. A bracketed name such as [Slash] selects a physical key. By default,
Spot sends a press followed by a release for each key. Use --action to send one
action instead.

Spot interprets printable keys using a US keyboard layout because send-key does
not receive physical keyboard input. The generated text and physical key may
differ on other layouts. Use spot send when exact text matters.

Examples:
  spot send-key enter
  spot send-key ctrl+c
  spot send 'make test' && spot send-key enter
  spot send-key -b logs ctrl+c
  spot send-key shift+left shift+left
  spot send-key --action release ctrl+[KeyQ]

Usage:
  spot block send-key KEY... [flags]

Options:
  -b, --block BLOCK      send to block BLOCK
  -s, --session SESSION  use session SESSION
  -w, --window WINDOW    use window WINDOW
      --action ACTION    send one ACTION for each key: press, release, or repeat
  -h, --help             help for send-key

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot block capture

```text
Print the screen and scrollback of a terminal block.

When --block is omitted, Spot uses SPOT_BLOCK if it names a live block. Otherwise,
it uses the focused block of the default window. Text is the default format.
HTML preserves rendered styling. VT preserves terminal control sequences. Output
always ends with a newline.

A terminal keeps about 64 MiB of scrollback. That is roughly 100,000 lines of
plain text at 80 columns, and fewer in a wider terminal or with styled output.
Once the limit is reached, the oldest lines are dropped.

Examples:
  spot block capture
  spot block capture -b logs --trim > screen.txt
  spot block capture --format=html > screen.html
  spot block capture -s build -w 2

Usage:
  spot block capture [flags]

Options:
  -b, --block BLOCK      select block BLOCK
  -s, --session SESSION  use session SESSION
  -w, --window WINDOW    use window WINDOW
      --format FORMAT    output FORMAT: text, html, or vt (default text)
      --trim             remove trailing blank lines
      --unwrap           join soft-wrapped lines
  -h, --help             help for capture

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot block zoom

```text
Zoom a block to fill its window.

Zoom changes only how the block is displayed. It does not change the underlying
window layout. Without --on or --off, the command toggles the current zoom state.
Use --on or --off to set the state explicitly.

BLOCK may be passed as an argument or with --block. If BLOCK is omitted, Spot
uses SPOT_BLOCK when it identifies a live block. Otherwise, Spot uses the focused
block in the default window.

Examples:
  spot block zoom
  spot block zoom --off
  spot block zoom -b logs --on

Usage:
  spot block zoom [BLOCK] [flags]

Options:
  -b, --block BLOCK      select block BLOCK
  -s, --session SESSION  use session SESSION
  -w, --window WINDOW    use window WINDOW
      --on               enable zoom
      --off              disable zoom
  -h, --help             help for zoom

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot block move

```text
Move a block next to an anchor block.

DIRECTION selects BLOCK's new position relative to ANCHOR. It must be right,
left, above, or below. The two blocks may be in different windows, but both
must be visible and belong to the same session.

If BLOCK is omitted, Spot uses SPOT_BLOCK when it identifies a visible block.
Otherwise, Spot uses the focused block in the default window. The --ratio flag
sets the percentage of the resulting split assigned to BLOCK. PCT must be
between 1 and 99.

If a block label is also a direction word, identify the block by its full block
ID or a hexadecimal ID suffix.

Examples:
  spot block move below editor
  spot block move logs right editor --ratio 30
  spot block move c2a9f3 above 1bc2a9 -s work

Usage:
  spot block move [BLOCK] DIRECTION ANCHOR [flags]

Options:
      --ratio PCT        give the moved block PCT percent of the split (default 50)
  -s, --session SESSION  use session SESSION
  -w, --window WINDOW    use window WINDOW
  -h, --help             help for move

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot block swap

```text
Swap the layout positions of two visible blocks.

The blocks may be in different windows, but they must belong to the same
session. Spot resolves both block arguments before changing the layout. The
surrounding layout is unchanged.

Examples:
  spot block swap editor logs
  spot block swap c2a9f3 1bc2a9

Usage:
  spot block swap BLOCK OTHER [flags]

Options:
  -s, --session SESSION  use session SESSION
  -w, --window WINDOW    use window WINDOW
  -h, --help             help for swap

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot block stream

```text
Stream block data

Usage:
  spot block stream BLOCK [DATA_REF] [flags]

Options:
  -h, --help  help for stream

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot block call

```text
Call a method exposed by a block.

Use spot block inspect to list methods and spot block inspect --json to view their
schemas.

METHOD is the block's method name. ARGS must be a JSON object. Pass the object
directly, use @path to read it from a file, or use - to read it from stdin. When
ARGS is omitted, the request sends no arguments.

When --block is omitted, Spot uses SPOT_BLOCK if it names a live block. Otherwise,
it uses the focused block of the default window.

Method results are JSON. Output written to a terminal uses two-space indentation.
Redirected output stays on one line for use in scripts.


Examples:
  spot block call process
  spot block call -b c2a9f3 write '{"data":"ls\n"}'
  spot block call -b logs format @request.json
  echo '{"format":"text","trim":true}' | spot block call format -

Usage:
  spot block call METHOD [ARGS] [flags]

Options:
  -b, --block BLOCK      select block BLOCK
  -s, --session SESSION  use session SESSION
  -w, --window WINDOW    use window WINDOW
  -h, --help             help for call

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot block rename

```text
Change a block's label to LABEL.

If BLOCK is omitted, Spot uses SPOT_BLOCK if it names a live block. Otherwise, it uses the focused block of the default window.

Usage:
  spot block rename [BLOCK] LABEL [flags]

Options:
  -s, --session SESSION  use session SESSION
  -w, --window WINDOW    use window WINDOW
  -h, --help             help for rename

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot block close

```text
Close blocks

Usage:
  spot block close BLOCK... [flags]

Options:
  -s, --session SESSION  use session SESSION
  -w, --window WINDOW    use window WINDOW
  -h, --help             help for close

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot client

```text
Inspect the clients connected to the server.

A client is one program connected to the server, such as Spot.app or this
command. Each client says what it is when it connects, and a person may give
it a label.

Usage:
  spot client [command] [flags]

Commands:
  ls, list  List clients
  inspect   Inspect a client

Options:
  -h, --help  help for client

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot client ls

```text
List the clients connected to the server.

Each client says what it is when it connects. The label is the name a person
gave it, and two clients may share one. Command line clients such as this one
are hidden unless --all is given. With --json, the output is the server's full
reply, including command line clients. Use -s to list only the clients
attached to one session.

Examples:
  spot client ls
  spot client ls -s work
  spot client ls --all
  spot client ls -q

Usage:
  spot client ls [flags]

Options:
  -s, --session SESSION  use session SESSION
      --all              include command line clients
      --json             output clients as JSON
  -q, --quiet            print IDs only, one per line
      --short            show short IDs (--short=false shows full IDs) (default true)
  -h, --help             help for ls

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot client inspect

```text
Show one client and the actions it offers.

CLIENT is a client ID, label, or ID suffix. With no CLIENT, -C or SPOT_CLIENT
names the client, and otherwise the app client is used when exactly one is
connected.

Examples:
  spot client inspect studio
  spot client inspect 3f9a
  spot client inspect --json

Usage:
  spot client inspect [CLIENT] [flags]

Options:
      --json  output the client and its actions as JSON
  -h, --help  help for inspect

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot events

```text
Stream server events as they occur.

Without --session, events follows session creation, removal, state changes, and
server connectivity for the whole server. Use --session to follow one session,
including custom events emitted by its blocks. Use --all to follow every server
event, including clients joining, leaving, and changing.

The default format writes one human-readable line per event. With --json, each
line contains the same event JSON object sent by the server, compacted onto one
line. Output is flushed after every event so pipelines can process events as
they arrive.

The command runs until interrupted or the server disconnects. --timeout limits
connecting and starting event delivery. It does not limit how long events
are streamed.

Examples:
  spot events
  spot events -s build
  spot events --all
  spot events --json | jq -c 'select(.type == "session_created")'

Usage:
  spot events [flags]

Options:
  -s, --session SESSION  use session SESSION
      --all              follow every server event, including clients joining, leaving, and changing
      --json             output events as newline-delimited JSON
  -h, --help             help for events

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot wait

```text
Wait for a block, window, or session to end.

Targets may be IDs, labels, ID suffixes, or a window's one-based position. If a
target matches more than one resource, use a full ID.

For a terminal block, wait returns the child process's exit status. It does not
wait for the block itself to close, so it also works with terminals created with
--keep-open.

If a terminal closes before reporting a child exit, wait returns 1. A block that
closes just as wait starts also returns 1, because Spot can no longer tell what
kind of block it was. A target that was already closed when wait started is
reported as not found, with status 3.

If Spot cannot determine a terminal child's exit status, wait returns 1. Statuses
above 255 are reduced modulo 256 to match shell behavior. A child's status is
returned even when it matches one Spot uses for its own errors, such as 2 for a
bad command line. With --json, a bad command line writes nothing to stdout,
while a child's exit writes its payload.

Waiting for any other block, a window, or a session succeeds when that resource
closes or is destroyed.

By default, wait runs until the target ends or the server disconnects. Use --for
to limit the wait. The global --timeout still limits connections and individual
API requests, but it does not limit event delivery. With --json, the command
writes the payload that ended the wait as one line of JSON.

Examples:
  spot wait c2a9f3
  spot wait build
  spot wait 2 -s work
  spot wait --for 10m $B || echo timed out

Usage:
  spot wait TARGET [flags]

Options:
  -s, --session SESSION  use session SESSION
  -w, --window WINDOW    use window WINDOW
      --for DURATION     give up after DURATION
      --json             output the terminating payload as JSON
  -h, --help             help for wait

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot api

```text
Inspect and call methods exposed by the server's control API.

Use call to run a method by name. Use list to discover the methods exposed by
the connected server, including methods provided by block creators. Use describe
to read one method's schemas, examples, and validation rules.

Examples:
  spot api call server.status
  spot api call -s work session.view
  spot api list
  spot api describe session.new_split

Usage:
  spot api [command] [flags]

Commands:
  call      Call a server API method
  list, ls  List server API methods
  describe  Describe a server API method

Options:
  -h, --help  help for api

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot api call

```text
Call one method exposed by the server's control API.

METHOD is the API method name, such as server.status. ARGS must be a JSON object.
Pass the object directly, use @path to read it from a file, or use - to read it
from stdin. When ARGS is omitted, the request sends no arguments.

Methods that take a session_id require the connection to attach to that session.
Use --session to resolve a session by ID or label and attach before the request.
The command adds session_id to ARGS when it is missing. If ARGS already contains
session_id, the value is preserved and must match the selected session. Without
--session, a top-level session_id in ARGS is used for the attachment.

Method results are JSON. Output written to a terminal uses two-space indentation.
Redirected output stays on one line for use in scripts.

Examples:
  spot api call server.status
  spot api call -s work session.view | jq '.windows | length'
  spot api call session.create @layout.json
  echo '{"label":"x"}' | spot api call session.create -

Usage:
  spot api call METHOD [ARGS] [flags]

Options:
  -s, --session SESSION  use session SESSION
  -h, --help             help for call

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot api list

```text
List methods exposed by the connected server.

The default output has separate tables for regular API methods and methods
provided by block creators. Use --quiet to print only method names, one per line.
Use --json to print the complete help document returned by the server.

Usage:
  spot api list [flags]

Options:
  -q, --quiet  print method names only
      --json   output the API help document as JSON
  -h, --help   help for list

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot api describe

```text
Describe one method exposed by the connected server.

The default output includes the method's description and any available schemas,
examples, and validation rules. Use --json to print the method's entry from the
server's help document.

Usage:
  spot api describe METHOD [flags]

Options:
      --json  output the method description as JSON
  -h, --help  help for describe

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot actions

```text
List the actions that a client or the server offers.

With -C or SPOT_CLIENT, this lists the actions that client offers, as it most
recently reported them to the server. Otherwise it lists the actions the server
offers: those that init.lua defines with rex.action, followed by those of every
block type. A key binding can name any action in either list.

The ARGS column lists each action's arguments. An argument followed by ? is
optional.

Examples:
  spot actions
  spot -C studio actions
  spot actions --json

Usage:
  spot actions [flags]

Options:
      --json  output actions as JSON
  -h, --help  help for actions

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot server

```text
Manage the Spot server

Usage:
  spot server [command] [flags]

Commands:
  run        Run a foreground server
  start      Start a persistent server
  status     Show server status
  logs       Show detached server logs
  tailscale  Manage the server's Tailscale node
  stop       Stop the server
  install    Start your server at boot and keep it running
  uninstall  Stop starting your server on its own

Options:
  -h, --help  help for server

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot server run

```text
Run a Spot server in the foreground until it is stopped.

Ctrl+C, SIGTERM, and spot server stop end the server after it saves its sessions.

On Unix, what SIGHUP does depends on how the server runs. A server in a terminal saves and stops, because closing a terminal sends SIGHUP. A server with no terminal, such as one that systemd, launchd, or a container runtime runs, logs the signal and keeps running. A server started under nohup keeps ignoring the signal. A server that spot server start launched reopens its log file instead. See spot server logs --help.

If nothing reads the server's output any more, for example because tee exited when its terminal closed or an ssh connection dropped, the server keeps running and its log lines are lost. Stop it with spot server stop.

Usage:
  spot server run [flags]

Options:
      --listen ENDPOINT                   listen on ENDPOINT (default: the local Spot Unix socket, or the Spot named pipe on Windows)
      --extra-listen ENDPOINT             also listen on unix, http, tailnet, tailnet-serve, or login-server ENDPOINT (repeatable, but not tailnet-serve or login-server on Windows)
      --socket-mode MODE                  set Unix socket permissions to MODE, owner and group bits only (default 0600, not available on Windows)
      --allow-anonymous                   admit anonymous callers on plain TCP listeners (every connection gets full access)
      --tailnet-allow-identified          admit every identified caller through the host's tailscaled (default: node owner)
      --tailscaled-socket PATH            use the tailscaled LocalAPI socket at PATH (default: platform socket)
      --tailscale-allow-tailnet-members   allow any tailnet member permitted by ACLs to reach Spot
      --exit-empty                        stop when no sessions or control connections remain
      --websocket-origin-pattern PATTERN  allow browser WebSockets from cross-origin PATTERN (repeatable)
      --block-dir DIR                     discover executable block plugins in DIR (repeatable)
      --block-plugin-reload               reload block plugins after source changes
      --state-dir DIR                     store persistent server state below DIR
      --restore                           restore the saved sessions (false starts without them and saves nothing) (default true)
      --no-fs                             leave out the fs block, so that clients cannot copy files to or from this machine with spot cp
      --config PATH                       read the config file at PATH (default: SPOT_CONFIG, else spot/init.lua in the config directory)
      --max-sessions N                    refuse new sessions once the server holds N (0 for no limit) (default 64)
      --max-blocks N                      refuse new blocks once the server holds N across all sessions (0 for no limit) (default 1024)
      --max-windows N                     refuse new windows once a session holds N (0 for no limit) (default 64)
      --max-panes N                       refuse new panes once a window holds N (0 for no limit) (default 64)
      --tailscale                         also serve the API over the tailnet as an embedded tsnet node
      --tailscale-hostname NAME           tailnet device NAME for --tailscale (default spot)
      --tailscale-control-url URL         register the tailnet node with the control server at URL, such as Headscale
      --tailscale-auth-key-file FILE      enroll --tailscale with the one-time auth key read from FILE ('-' for stdin)
      --tailscale-advertise-tag TAG       advertise ACL TAG (tag:name) when --tailscale enrolls the node (repeatable)
      --log-format FORMAT                 write server logs as FORMAT: text or json (default text)
      --log-level LEVEL                   log at LEVEL and above: debug, info, warn, or error (default info, or debug if -v is given without this flag)
      --log-max-size SIZE                 empty the log file on stderr before it grows past SIZE, such as 50MiB (0 disables)
  -h, --help                              help for run

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot server start

```text
Start a persistent server.

If the server is already running, this command succeeds and leaves it as it is. Start options apply only to a new server. A running server keeps its settings until you restart it.

If you pass --env and this command does not launch the server, it prints a warning that names the variables it could not apply. To apply them, stop the server and run this command again, or set them in the service that starts the server, such as a systemd unit.

The log size limit applies only to the file created for a detached server. Spot clears that file before a write would exceed --log-max-size.

Usage:
  spot server start [flags]

Options:
      --extra-listen ENDPOINT             also listen on unix, http, tailnet, tailnet-serve, or login-server ENDPOINT (repeatable, but not tailnet-serve or login-server on Windows)
      --socket-mode MODE                  set Unix socket permissions to MODE, owner and group bits only (default 0600, not available on Windows)
      --allow-anonymous                   admit anonymous callers on plain TCP listeners (every connection gets full access)
      --tailnet-allow-identified          admit every identified caller through the host's tailscaled (default: node owner)
      --tailscaled-socket PATH            use the tailscaled LocalAPI socket at PATH (default: platform socket)
      --websocket-origin-pattern PATTERN  allow browser WebSockets from cross-origin PATTERN (repeatable)
      --block-dir DIR                     discover executable block plugins in DIR (repeatable)
      --block-plugin-reload               reload block plugins after source changes
      --state-dir DIR                     store persistent server state below DIR
      --restore                           restore the saved sessions (false starts without them and saves nothing) (default true)
      --config PATH                       read the config file at PATH (default: SPOT_CONFIG, else spot/init.lua in the config directory)
      --max-sessions N                    refuse new sessions once the server holds N (0 for no limit) (default 64)
      --max-blocks N                      refuse new blocks once the server holds N across all sessions (0 for no limit) (default 1024)
      --max-windows N                     refuse new windows once a session holds N (0 for no limit) (default 64)
      --max-panes N                       refuse new panes once a window holds N (0 for no limit) (default 64)
      --tailscale-allow-tailnet-members   allow any tailnet member permitted by ACLs to reach Spot
      --tailscale                         also serve the API over the tailnet as an embedded tsnet node
      --tailscale-hostname NAME           tailnet device NAME for --tailscale (default spot)
      --tailscale-control-url URL         register the tailnet node with the control server at URL, such as Headscale
      --tailscale-auth-key-file FILE      enroll --tailscale with the one-time auth key read from FILE
      --tailscale-advertise-tag TAG       advertise ACL TAG (tag:name) when --tailscale enrolls the node (repeatable)
      --log-format FORMAT                 write server logs as FORMAT: text or json (default text)
      --log-level LEVEL                   log at LEVEL and above: debug, info, warn, or error (default info, or debug if -v is given without this flag)
      --log-max-size SIZE                 limit the active detached log to SIZE by clearing old contents (0 disables) (default 50MiB)
      --env NAME                          pass environment variable NAME or NAME=VALUE to a new server (repeatable)
      --elevated                          keep the administrator rights of a terminal opened with Run as administrator, and admit only programs with them (Windows only)
      --json                              output server information as JSON
  -h, --help                              help for start

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot server status

```text
Show server status

Usage:
  spot server status [flags]

Options:
      --json  output server information as JSON
  -h, --help  help for status

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot server logs

```text
Show logs captured for a server launched by spot server start.

Without --server, the command shows the log of the server that SPOT_SERVER names, and otherwise the log of your own server. The server must be on this machine.

On Windows, the server that spot server install runs as a Windows Service writes to this log too, so this command shows its output as well. As with spot server start, Spot clears that log before it grows past 50MiB.

Servers started by other service managers, such as systemd or launchd, log through that manager instead. For a personal server run by the systemd user unit that the Linux packages and the home-manager module install, run journalctl --user -u rex. For the shared server that the Linux packages and the NixOS module install, run journalctl -u spot.service.

On Unix, a log rotation tool that renames the log and creates a new file must then send SIGHUP to the server. Only a server that spot server start launched reopens its log on SIGHUP. See spot server run --help for what the signal does to other servers. On Windows, use a tool that copies the log and then empties it, or use --log-max-size. --follow continues across log rotation.

Usage:
  spot server logs [flags]

Options:
      --follow         follow appended log output until the server stops
      --state-dir DIR  read server logs below DIR
  -n, --lines N        show the newest N log lines (default 200)
      --all            show the entire available detached log
  -h, --help           help for logs

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot server tailscale

```text
Manage the server's Tailscale node

Usage:
  spot server tailscale [command] [flags]

Commands:
  on      Serve the API over the tailnet
  off     Stop serving the API over the tailnet
  logout  Sign out of Tailscale and stop tailnet serving
  login   Request a Tailscale sign-in link
  rename  Rename the enabled Tailscale node
  pair    Show a QR code to pair another device

Options:
  -h, --help  help for tailscale

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot server tailscale on

```text
Serve the API over the tailnet.

Running 'on' more than once succeeds. The setting lasts until the server stops, and a restarted server goes back to its start flags. To keep Tailscale on, start the server with --tailscale. On Windows, "spot server install -- --tailscale" does that each time the server starts. The first time a node is turned on, you sign in to Tailscale. The sign-in URL appears in the server log and in 'spot server status'.

To enroll a new node without a browser, use a one-time auth key. Pass --auth-key-file with a path, or '-' to read the key from stdin. The key itself cannot be given on the command line, because it would be visible in the process list. Only a node's first enrollment needs the key, because the server keeps the enrolled identity. The key is ignored while the node is already on. ACL tags given with --advertise-tag are also applied only when this call enrolls the node for the first time.

--control-url registers a node this call starts with another control server, such as Headscale. Each control server keeps its own saved login, so a node moved to a new one signs in again. To move a node that is already on, turn it off first. The server's --tailscale-control-url is used when this flag is left out.

Usage:
  spot server tailscale on [flags]

Options:
      --hostname NAME          tailnet device NAME when this call starts the node (defaults to the server's configured name)
      --allow-tailnet-members  allow any caller admitted by the tailnet instead of only this node's owner
      --auth-key-file FILE     enroll a new node with the one-time tailscale auth key read from FILE ('-' for stdin)
      --advertise-tag TAG      advertise ACL TAG (tag:name) when this call enrolls a new node (repeatable)
      --control-url URL        register a node this call starts with the control server at URL, such as Headscale
      --json                   output the resulting state as JSON
  -h, --help                   help for on

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot server tailscale off

```text
Stop serving the API over the tailnet.

Running 'off' more than once succeeds. Tailnet connections close while sessions keep running. You stay signed in, so the next 'on' reconnects without signing in again. Use 'logout' to forget this device.

Usage:
  spot server tailscale off [flags]

Options:
      --json  output the resulting state as JSON
  -h, --help  help for off

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot server tailscale logout

```text
Sign out of the enabled Tailscale node and stop tailnet serving. The next 'on' must sign in again. If already off, this leaves the saved login unchanged.

Usage:
  spot server tailscale logout [flags]

Options:
  -h, --help  help for logout
      --json  output the resulting state as JSON

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot server tailscale login

```text
Request a sign-in link for the enabled Tailscale node. Tailscale can take a few seconds to produce the link. If none is shown, run the command again or check 'spot server status'.

Usage:
  spot server tailscale login [flags]

Options:
  -h, --help  help for login
      --json  output the resulting state as JSON

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot server tailscale rename

```text
Rename the enabled Tailscale node without restarting or signing in again. NAME must be one DNS label of 1 to 63 ASCII letters, digits, or hyphens, with no leading or trailing hyphen. The new DNS name may appear after this command returns.

Usage:
  spot server tailscale rename NAME [flags]

Options:
  -h, --help  help for rename
      --json  output the resulting state as JSON

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot server tailscale pair

```text
Show the server's tailnet address as a QR code to scan with Spot on another device.

The code holds only the address, not a credential. The other device must be on the same tailnet. Tailscale must be on and its HTTPS address ready.

Usage:
  spot server tailscale pair [flags]

Options:
  -h, --help  help for pair
      --json  output the address as JSON

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot server stop

```text
Stop the server.

Stopping the server ends every program running in its sessions.

Without --server, the command stops the server that SPOT_SERVER names, as other commands use it, and otherwise your own server on this machine. In a Spot terminal, SPOT_SERVER names the server that the terminal belongs to. The command never stops a server on another machine. If --server or SPOT_SERVER names one, it reports an error instead.

With --if-idle, the server stops only if it has no sessions and no other client is connected. Otherwise it keeps running, and the command says what is using it and exits with status 1. A client that connects at the same moment is refused, so it never starts work that the stop would end.

With --discard, the command also deletes the server's saved sessions once it has stopped, so the next start begins with none. If no server is running, it only deletes them. If the stop is refused, nothing is deleted. Pass --state-dir if the server was started with one.

--if-idle needs a server recent enough to support it. With an older server, the command leaves the server running and exits with status 4. Without --if-idle, spot server stop works with a server of any version.

Usage:
  spot server stop [flags]

Options:
      --discard        delete the saved sessions once the server has stopped
  -h, --help           help for stop
      --if-idle        stop only if the server has no sessions and no other connected clients
      --state-dir DIR  find the saved sessions for --discard below DIR

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot server install

```text
Install a Spot server, locally or remotely.

For local installations, this is only supported on Linux with systemd and
Windows systems today. For remote installations, this is only supported when
targeting Linux with systemd. On other systems, please refer to the 
documented installation instructions: 
https://www.superlogical.com/rex/docs/installation

On Linux, this enables the the spot.socket unit and account lingering (if 
possible), so that Spot starts up automatically on system boot. Root isn't
required. If you pass --user, the server starts only when you log in
and stops when you log out (instead of at boot).

On Windows, this creates a Windows Service that runs the server as your
account, starting at boot. This requires administrator rights. The command
will ask for your Windows password. This is stored with the service, not with
Spot. If you pass --user, no administrator rights are required and the server
starts on account login via a user registry key.

Running this command multiple times is safe (it may overwrite your prior
configuration if you are changing it). Running this command after you've
ran the package installer is also safe.

With an ssh:// endpoint, the command sets up a server remotely. Each command
that is run is output first with confirmation required. Pass --yes to 
automate the whole thing.

Usage:
  spot server install [flags] [ssh://[USER@]HOST[:PORT]] [-- SERVER-FLAG...]

Options:
      --user          start the server when you sign in and stop it when you sign out, instead of at boot
      --json          output what the command did as JSON
      --package       over ssh, install the Spot package for the whole machine through sudo
      --label LABEL   over ssh, add the machine to your hosts as LABEL (default its host name)
      --channel NAME  over ssh, install from the release channel NAME: stable, preview, or snapshot
      --yes           over ssh, answer yes to every question
  -h, --help          help for install

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot server uninstall

```text
Undo "spot server install".

On Linux, this disables and stops spot.socket and spot.service, and removes the copies of them that spot server install wrote to ~/.config/systemd/user. Stopping the server ends every program running in its sessions. Units that a package installed stay in place, disabled. If ~/.config/systemd/user has a spot.service or spot.socket that spot did not write, such as one from the home-manager module, nothing is disabled or removed.

Lingering stays on, because other services of your account may need it. Turn it off with "loginctl disable-linger".

On Windows, this stops and deletes the Windows Service that spot server install created, which ends every program running in its sessions. It also unregisters the "Spot Server" source of the Event Log, unless the service of another account still uses it. Removing the service needs a terminal started with "Run as administrator". Your account keeps the right to log on as a service, because other services may need it.

It also deletes the value named "Spot Server" that spot server install --user added to HKCU\Software\Microsoft\Windows\CurrentVersion\Run, which needs no administrator rights. A server that the value started keeps running, along with its sessions. Stop it with "spot server stop".

--user is accepted so that both commands take the same flags. Uninstall does the same with or without it.

With an ssh:// endpoint, the command runs "spot server uninstall" on that machine instead, after asking. Spot stays installed there, and the machine stays in your hosts. The command says how to remove each.

Usage:
  spot server uninstall [ssh://[USER@]HOST[:PORT]] [flags]

Options:
      --user  undo a spot server install --user
      --json  output what the command did as JSON
      --yes   over ssh, answer yes to every question
  -h, --help  help for uninstall

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot config

```text
Spot reads one configuration file per account, init.lua. It binds keys with rex.bind and takes them away with rex.unbind.

The file is SPOT_CONFIG when that variable is set. Otherwise it is spot/init.lua in the account's configuration directory, which is $XDG_CONFIG_HOME/spot or ~/.config/spot on macOS and Linux, and %AppData%\spot on Windows.

Usage:
  spot config [command] [flags]

Commands:
  check   Load the config file and report what it found
  reload  Make the server read the config file again

Options:
  -h, --help  help for config

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot config check

```text
Load the config file and report what it found. Without PATH, the account's own init.lua is used.

The report covers:

  - where the file is, and whether it exists
  - how many keys it binds and unbinds
  - how many modes it uses and actions it defines
  - the settings in force, and where each came from
  - the Program Resume trust rules in force
  - the errors and warnings from loading it

This command only loads the file. It cannot find some mistakes, such as binding an action that neither this file nor the client has, or unbinding a key that nothing was bound to. Those depend on which client is asking, and "spot keymap" reports them.

The file is loaded by this spot binary, so it is checked against the functions and fields this version of Spot knows. A server running a different version may read it differently. "spot keymap" asks the running server instead.

A trust rule names a command that Spot may start again by itself after a restart. Each rule shows its command, the directories it is limited to if it has any, how many flags of the original command it keeps and drops, and whether it resumes a program that sends no report. When the file changed part of a rule, the line that changed it is shown next to that part. Rules that are not in force are listed last, each with the line that left it out.

The exit status is 1 if the report includes an error.

Usage:
  spot config check [PATH] [flags]

Options:
      --json  output the result as JSON
  -h, --help  help for check

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot config reload

```text
Make the server read the config file again and tell every client connected to it that their keys may have changed.

The output includes a generation, which counts the times this server has read the file, including reads that failed. A client compares it with the last one it saw to tell whether its keymap is out of date.

If a read fails, the server keeps the keys from the last one that worked. This command reports only problems in the file itself. To find problems that depend on a client's own bindings, use "spot keymap".

Run this on the server's own machine. It uses the server's local socket, and a remote caller is refused.

The exit status is 1 if any problem is an error.

Usage:
  spot config reload [flags]

Options:
      --json  output the result as JSON
  -h, --help  help for reload

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot keymap

```text
Show what each key does, as the server resolves it. The server combines three layers. The shortcuts recorded in the client's own settings come first, then the config file's bindings, then the bindings the client ships with.

Without --request, this command sends no bindings or actions of its own. The output is then the config file's bindings alone, and a binding that names an action is not checked against any client's list of actions. Pass a client's own request to see the keymap that client receives. If that request sets server_actions, the output lists the same actions the client receives.

Bindings are listed with the top of each key's stack first, which is the order a client tries them in. A binding in a mode is listed as the config file writes it, such as resize/left, and applies only while a client has that mode active. When there are modes, a table of them follows the bindings. The exit status is 1 if any problem is an error.

Examples:
  spot keymap
  spot keymap --request client.json
  spot keymap --json | jq '.bindings[] | select(.keys[0] == "cmd+d")'

Usage:
  spot keymap [flags]

Options:
      --request FILE  send the client.keymap request in FILE ("-" reads stdin)
      --json          output the response as JSON
  -h, --help          help for keymap

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot login-server

```text
Run the login server, which connects each caller to the Spot server of an account they are allowed to use.

The login server runs as root. It identifies each caller, selects an operating system account through the accounts file, and starts or reuses a Spot server for that account. It proxies each accepted connection to the selected server.

Clients select an account with https://ACCOUNT@host:port. Tailnet listeners admit every identified caller because the accounts file controls authorization. Local users use sudo to request another account.

Send SIGHUP to reload the accounts file. Reloading closes revoked connections but leaves account servers and sessions running.

Usage:
  spot login-server [flags]

Options:
      --listen ENDPOINT         listen on the root-only Unix ENDPOINT (default: unix://RUNTIME-ROOT/login-server.sock)
      --extra-listen ENDPOINT   also listen on unix, http, tailnet, or tailnet-serve ENDPOINT (repeatable)
      --allow-anonymous         admit anonymous callers on plain TCP listeners (every connection gets full access)
      --tailscaled-socket PATH  use the tailscaled LocalAPI socket at PATH (default: platform socket)
      --accounts FILE           map callers to accounts with the HuJSON FILE (default /etc/spot/accounts.jsonc, or /usr/local/etc/spot/accounts.jsonc on FreeBSD)
      --runtime-root DIR        keep the socket and accounts/ below DIR (default: $SPOT_RUNTIME_DIR, else /run/spot, or /var/run/spot on FreeBSD)
      --pam                     open PAM sessions and run PAM account checks (default true, --pam=false uses shadow-based checks and no login session)
      --pam-service NAME        use the PAM policy for service NAME (default spot-login-server)
      --log-format FORMAT       write server logs as FORMAT: text or json (default text)
  -h, --help                    help for login-server

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot hosts

```text
List and change your hosts, the other Spot servers you connect to by label.

Your home keeps your hosts, so every device that follows the same home sees the same list. The hosts of this machine's own server always count too, whatever your home is. If a host of this machine and a host of your home have the same label, this machine's host wins.

A new host goes to your home. A change to a host goes to the server the host came from. If your home is away, the change is held on this machine and sent the next time spot hosts reaches your home. Until then, the list shows the hosts your home had when it was last reached.

To use a host, give its label to --server, as in "spot -S studio session ls".

Without a command, list your hosts. The --server option and SPOT_SERVER do not change which servers this command talks to.

Usage:
  spot hosts [command] [flags]

Commands:
  list    List your hosts
  add     Add a host to your home
  edit    Change a host
  remove  Remove a host
  check   Check which hosts can be reached from here

Options:
      --json  output the hosts as JSON
  -h, --help  help for hosts

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot hosts list

```text
List the hosts your home keeps, including changes held for it, and the hosts of this machine's own server.

FROM says which server a host came from, and is left out when your home is this machine. SOURCE is the init.lua line that declares a host, "stored" for a host added with spot hosts, or "held" for a host not yet sent to your home.

If your home is away, the list shows the hosts it had when it was last reached, and says how long ago that was. Warnings go to standard error.

Usage:
  spot hosts list [flags]

Options:
      --json  output the hosts as JSON
  -h, --help  help for list

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot hosts add

```text
Add a host called LABEL, reached at each ENDPOINT in turn. An endpoint takes the same forms as --server.

A socket path, such as unix:///tmp/spot.sock, works only on a device where the path exists, such as the local end of an ssh -L forward. Other devices skip it and try the next endpoint.

The host goes to your home, so every device that follows your home sees it. No other host of yours may have the same label, ignoring case.

If your home is away, the host is held on this machine and listed at once. It is sent the next time spot hosts reaches your home.

Usage:
  spot hosts add LABEL ENDPOINT... [flags]

Options:
      --icon NAME  show the icon NAME next to the host
  -h, --help       help for add

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot hosts edit

```text
Change the host called LABEL, ignoring case. Give at least one option. --endpoint replaces all of the host's endpoints, and may be given more than once.

The change goes to the server the host came from: your home, or this machine. Editing a host declared in init.lua stores a host that takes the declaration's place. The line stays in the file, but no longer has an effect.

If the host is your home's and your home is away, the change is held on this machine and sent the next time spot hosts reaches your home.

Usage:
  spot hosts edit LABEL [flags]

Options:
      --label NEW          rename the host to NEW
      --endpoint ENDPOINT  reach the host at ENDPOINT (repeatable, replaces all endpoints)
      --icon NAME          show the icon NAME next to the host (empty removes it)
  -h, --help               help for edit

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot hosts remove

```text
Remove the host called LABEL, ignoring case, from the server it came from: your home, or this machine.

Removing a host declared in init.lua hides it. The line stays in the file, but no longer has an effect.

If the host is your home's and your home is away, the removal is held on this machine and sent the next time spot hosts reaches your home.

Usage:
  spot hosts remove LABEL [flags]

Options:
  -h, --help  help for remove

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot hosts check

```text
Try to reach each of your hosts, or only the hosts called LABEL, ignoring case. All hosts are tried at once, and each one has up to --timeout to answer.

STATUS is one of:

  reachable                a Spot server answered at ENDPOINT
  not reachable from here  nothing answered, but the host may work from another network or device
  down                     a machine answered, but not a Spot server

DETAIL says why a host could not be reached. For a reachable host, it says when the address now leads to a different machine than the one you added.

The check succeeds whatever it finds. Commands that connect to a host try the address that answered first.

Usage:
  spot hosts check [LABEL...] [flags]

Options:
      --json  output the results as JSON
  -h, --help  help for check

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot whoami

```text
Show your identity, server, and Spot location.

This command outputs a variety of information to answer "who/where am I?"
such as your identity as seen by the server, the server you're connected
to and via what mechanism, the various identifiers of the server, the
location within Spot you're running this command (session, window, block),
etc.

This command is particularly useful to get the proper IDs for API calls
and to verify you're talking to the server and in the contet you expect.
You can use the --json flag to get a machine readable format.

Usage:
  spot whoami [flags]

Options:
      --json  output identity, server, and location as JSON
  -h, --help  help for whoami

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot completion

```text
Generate shell completion scripts for Spot.

Usage:
  spot completion [command] [flags]

Commands:
  bash        Generate Bash completion
  zsh         Generate Zsh completion
  fish        Generate Fish completion
  powershell  Generate PowerShell completion
  nu          Generate Nushell completion

Options:
  -h, --help  help for completion

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot completion bash

```text
Print a Bash completion script. Load it with source <(spot completion bash), or save it in a bash-completion directory.

Usage:
  spot completion bash [flags]

Options:
  -h, --help  help for bash

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot completion zsh

```text
Print a Zsh completion script. Install it with spot completion zsh > "${fpath[1]}/_rex".

Usage:
  spot completion zsh [flags]

Options:
  -h, --help  help for zsh

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot completion fish

```text
Print a Fish completion script. Install it with spot completion fish > ~/.config/fish/completions/spot.fish.

Usage:
  spot completion fish [flags]

Options:
  -h, --help  help for fish

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot completion powershell

```text
Print a PowerShell completion script. Add it to your PowerShell profile.

Usage:
  spot completion powershell [flags]

Options:
  -h, --help  help for powershell

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot completion nu

```text
Print a Nushell completion script. Add it to your config.nu.

Usage:
  spot completion nu [flags]

Options:
  -h, --help  help for nu

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot terminfo

```text
Spot carries its own terminfo entry, xterm-rex, describing what its terminals support.

A terminal claims it wherever this account is set up for it, unless SPOT_TERM names another entry. Run "spot terminfo setup" once per account, and "spot terminfo status" to see what this machine would decide.

Usage:
  spot terminfo [command] [flags]

Commands:
  status  Report the TERM a new terminal would be given, and why
  setup   Install Spot's terminfo entry and ssh guard
  remove  Remove the ssh guard, leaving the terminfo entry installed
  show    Print the terminfo source
  host    Install Spot's terminfo entry on other machines

Options:
  -h, --help  help for terminfo

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot terminfo status

```text
Report the TERM a new terminal would be given, what was examined to decide it, and, when this account is not set up, which command fixes it.

A server claims xterm-rex wherever that is safe and keeps xterm-256color everywhere else. Naming an entry in SPOT_TERM overrides that and gives every terminal that name, which makes SPOT_TERM=xterm-256color the off switch. The value "auto" asks for the rule the server already follows.

The report covers the terminfo entry, the ssh client, both guard files, the hosts that have been recorded, and which configuration is responsible for what ssh would actually send.

Nothing of yours is changed and no host is contacted. The one file written is a throwaway copy of Spot's guard, used to ask ssh what that guard would do on its own.

Usage:
  spot terminfo status [flags]

Options:
      --json  output the report as JSON
  -h, --help  help for status

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot terminfo setup

```text
Install xterm-rex where programs find it, and configure ssh so that the name is not sent to a host that does not have the entry.

The command installs the entry in ~/.terminfo, writes a guard to Spot's configuration directory, and adds one Include line at the top of ~/.ssh/config. The guard is ssh configuration that replaces the terminal type for hosts without the entry. The command then asks ssh what it would send to such a host, and reports the answer.

If your ssh configuration already includes a guard, as it does when home-manager manages it with Spot's module, the guard and the Include line are skipped, because they would add nothing.

The guard needs OpenSSH 7.8 or later, because an older ssh refuses any configuration that contains it. With an older ssh, only the entry is installed, and the command fails with a message that says why.

With --system the entry goes into /usr/share/terminfo and the guard into /etc/ssh/ssh_config.d/50-rex.conf, so that every account on this machine has both, root included. That needs root, and it is what makes programs started through sudo and su find the entry. On FreeBSD, where /etc/ssh/ssh_config reads no other files, it also adds an Include line for the guard's directory to the top of that file.

Run this once per account. It is safe to run again.

Two flags are meant for a program that sets an account up on someone's behalf. --entry-only installs the entry and leaves ssh configuration alone, so that the program can ask before it changes that. --json reports what the run did as one object instead of the lines a person reads.

A terminal uses the name only once both the entry and the guard are in place. SPOT_TERM can name another entry instead. "spot terminfo status" reports what this machine would do.

Usage:
  spot terminfo setup [flags]

Options:
      --entry-only  install the entry alone, for a program that adds the guard later (the name is claimed only once the guard is in place too)
      --dry-run     report what would change without writing anything
      --system      install the entry and the guard for every account on this machine
      --json        output what the run did as JSON
  -h, --help        help for setup

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot terminfo remove

```text
Remove Spot's ssh guard and the Include line that puts it into effect, so that ssh goes back to forwarding whatever TERM it is given.

With --system, the command removes the machine-wide guard /etc/ssh/ssh_config.d/50-rex.conf instead. On FreeBSD, it also removes the Include line that setup added to /etc/ssh/ssh_config. This needs root.

The terminfo entry stays installed in both cases. Programs in shells that are already running with TERM=xterm-rex need it, so no command deletes it. To remove it, delete the files by hand.

--json reports what the run did as one object instead of the lines a person reads, in the shape the setup uses.

Usage:
  spot terminfo remove [flags]

Options:
      --dry-run  report what would change without writing anything
      --system   remove the guard that every account on this machine shares
      --json     output what the run did as JSON
  -h, --help     help for remove

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot terminfo show

```text
Print the terminfo source.

Compile it on another machine with: spot terminfo show | tic -x -

Usage:
  spot terminfo show [flags]

Options:
  -h, --help  help for show

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot terminfo host

```text
Install xterm-rex on a remote host and record that it is there, so that ssh stops announcing xterm-256color to it.

A record is compared, as a whole and ignoring case, against the destination as ssh resolves it, so one machine can be recorded under more than one spelling. Only this account's own guard, written by "spot terminfo setup", lets recorded hosts through.

Usage:
  spot terminfo host [command] [flags]

Commands:
  install   Install Spot's terminfo entry on a remote host
  forget    Forget that a host has Spot's terminfo entry
  ls, list  List the hosts recorded as having Spot's terminfo entry

Options:
  -h, --help  help for host

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot terminfo host install

```text
Install xterm-rex on DESTINATION over ssh, and record the host so that ssh stops announcing xterm-256color to it.

The entry's source is piped to the remote tic, which compiles it into ~/.terminfo there. Nothing else on the remote host is touched, and no interactive session is started. Options after -- are passed to ssh, so "-- -p 2222" and "-- -J jump.example.com" work as usual.

The entry lands in the home directory of the account you connect as, while the record is kept per host. Another account on that host will not have the entry. Use "spot terminfo host forget" to undo a record.

What gets recorded is the spelling you typed, because that is what the guard compares against. When your ssh config rewrites it with HostName, that name is recorded as well, because a guard included after your Host blocks sees the rewritten one. Either way, other spellings of the same machine keep the old terminal type until you install to them too.

Usage:
  spot terminfo host install DESTINATION [-- SSH_OPTIONS...] [flags]

Options:
  -h, --help  help for install

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot terminfo host forget

```text
Remove HOST from the hosts file, so that ssh goes back to announcing xterm-256color to it.

Use this when the entry is gone from that host, or when you connect to it as an account that does not have it.

HOST is the spelling that was recorded, in any case. Run "spot terminfo host ls" to see them.

Usage:
  spot terminfo host forget HOST [flags]

Options:
  -h, --help  help for forget

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot terminfo host ls

```text
List the hosts recorded as having Spot's terminfo entry, one per line, in the order they were added.

Each line is compared, as a whole and ignoring case, against the destination as ssh resolves it. One machine can appear under more than one spelling, and each spelling is its own record.

Usage:
  spot terminfo host ls [flags]

Options:
      --json  output the list as JSON
  -h, --help  help for ls

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot skill

```text
Set up agents such as Claude Code and Codex to use Spot.

This installs two things into each agent: a skill to teach an agent how to
use Spot, and a hook (if the agent supports it), to tell the agent at the
start of each session the context of its Spot environment.

Both get their behavior and content from the spot CLI, so updating Spot 
automatically updates the skill in most cases.

All the subcommands are idempotent, or safe to run multiple times.

Usage:
  spot skill [command] [flags]

Commands:
  status  Report whether Spot's skill and hooks are installed
  setup   Install Spot's skill and hooks into agents
  remove  Remove Spot's skill and hooks from agents
  show    Print the guide that Spot's skill gives agents

Options:
  -h, --help  help for skill

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot skill status

```text
Report, for each agent Spot knows, whether the agent was found on this machine and whether Spot's skill and hooks are installed in it. Nothing is changed.

Each item is reported as one of:

  current      installed and up to date
  outdated     installed by an older Spot, or edited since
  missing      not installed
  foreign      a file of the same name that Spot did not install
  unreadable   the file could not be read
  unsupported  the agent cannot hold the item here

Usage:
  spot skill status [flags]

Options:
      --project  report on the current repository instead of your account
      --json     print the report as JSON
  -h, --help     help for status

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot skill setup

```text
Install Spot's skill and hooks into the agents found on this machine, or into the agents named with --agent. If no agent is found, the skill alone goes into the shared ~/.agents/skills directory that most agents read.

The skill goes into each agent's skill directory. Some agents share a directory, and it is written once. Hooks are added to each agent's settings file, and the rest of the file is left as it was. Some agents ask you to approve a new hook before they run it, and the output says how.

Each agent's files go into the config directory that its environment variable names, such as CLAUDE_CONFIG_DIR for Claude Code or CODEX_HOME for Codex, or into the agent's default directory when the variable is not set. If you use more than one config directory for an agent, run setup once for each, with the variable set to that directory. Running setup again is safe, and updates anything an older Spot installed.

Pass --session-naming to have agents name the session after their task. A first setup leaves it off. When you run setup again without the flag, each agent keeps the choice it was set up with, and a newly added agent follows the agents already set up if they agree. Pass --session-naming or --session-naming=false to set the choice for every agent at once.

If a skill named spot is already installed and Spot did not install it, it is left alone and reported as a conflict. Use --force to replace it.

Usage:
  spot skill setup [flags]

Options:
      --agent AGENT     use only AGENT, which is claude, codex, opencode or pi (repeatable)
      --project         set up the current repository instead of your account
      --dry-run         report what would change without changing anything
      --force           replace a skill named spot that Spot did not install
      --session-naming  tell agents to name the session after their task (omit to keep the installed choice)
      --json            print the result as JSON
  -h, --help            help for setup

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot skill remove

```text
Remove Spot's skill and hooks from every agent Spot knows, or from the agents named with --agent. Agents that are no longer installed are included, so nothing Spot installed is left behind.

Only files and hooks that Spot installed are removed, including older copies of the skill in other directories the agent reads. Other skills, hooks and settings are left as they were.

Usage:
  spot skill remove [flags]

Options:
      --agent AGENT  use only AGENT, which is claude, codex, opencode or pi (repeatable)
      --project      remove from the current repository instead of your account
      --dry-run      report what would change without changing anything
      --json         print the result as JSON
  -h, --help         help for remove

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot skill show

```text
Print the guide that Spot's skill gives agents.

An agent with the skill installed reads the guide through the skill. An agent without it can run this command to read the same guide.

Usage:
  spot skill show [flags]

Options:
  -h, --help  help for show

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot version

```text
Print version information.

This outputs the current Spot version as well as its API version. The API
version describes the API versions that this client can speak. To check
what versions a server can speak, use "spot whoami".

The --json flag can be used to get a machine-readable format of the
version information. This breaks down the version into subfields that are
more machine friendly, too.

Usage:
  spot version [flags]

Options:
      --json  output version information as JSON
  -h, --help  help for version

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```

## spot help

```text
Help provides help for any command in the application.
Simply type spot help [path to command] for full details.

Usage:
  spot help [command] [flags]

Options:
  -h, --help  help for help

Global options:
  -S, --server SERVER     connect to SERVER, a host's label or a server address (a value with a port is always an address)
  -C, --client CLIENT     act on client CLIENT, given as a label or ID
      --autostart         start a missing local server (default true)
      --timeout DURATION  limit each connection and nonstreaming request to DURATION (default 10s)
      --color WHEN        set color WHEN to auto, always, or never (default auto)
  -v, --verbose count     increase diagnostic verbosity (repeatable)
```
