package terminal

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/rvabraham/spot/server/blocks/terminal/internal/etcenv"
	"github.com/rvabraham/spot/server/blocks/terminal/internal/locale"
	"github.com/rvabraham/spot/server/internal/cgroup"
	"github.com/rvabraham/spot/server/internal/netapi"
	"github.com/rvabraham/spot/server/internal/programresume/trust"
	"github.com/rvabraham/spot/server/internal/session"
)

const Name = "com.superlogical.terminal"
const ShellFlavor = Name + ".shell"

type Creator struct {
	RexExecutable         string
	Cgroups               *cgroup.Manager
	ResumePolicy          func() *trust.Policy
	SubscribeResumePolicy func(func()) func()
	RestoringServerState  bool
	StateDir              string
	ResumeLogger          *slog.Logger
	resumeSweep           sync.Once
	term                  TermCache
}

func (c *Creator) ProgramResumePolicy() *trust.Policy {
	if c.ResumePolicy == nil {
		return nil
	}
	return c.ResumePolicy()
}

func (*Creator) Describe() session.CreatorInfo {
	return session.CreatorInfo{Title: "Terminal", Description: "A terminal that runs a shell or any other command-line program."}
}

func (*Creator) DescribeAPI(schema []byte) (session.CreatorAPIDescriptor, error) {
	var catalog struct {
		BlockTypes []struct {
			Creator string `json:"creator"`
			Methods []struct {
				Name        string          `json:"name"`
				Description string          `json:"description"`
				Input       json.RawMessage `json:"args_schema"`
				Output      json.RawMessage `json:"output_schema"`
				Actions     json.RawMessage `json:"actions"`
			} `json:"methods"`
		} `json:"block_types"`
	}
	if err := json.Unmarshal(schema, &catalog); err != nil {
		return nil, err
	}
	for _, block := range catalog.BlockTypes {
		if block.Creator != Name {
			continue
		}
		out := make(session.CreatorAPIDescriptor, len(block.Methods))
		for _, method := range block.Methods {
			value, err := json.Marshal(struct {
				Description string          `json:"description"`
				Input       json.RawMessage `json:"input_schema,omitempty"`
				Output      json.RawMessage `json:"output_schema,omitempty"`
				Actions     json.RawMessage `json:"actions,omitempty"`
			}{method.Description, method.Input, method.Output, method.Actions})
			if err != nil {
				return nil, err
			}
			out[method.Name] = value
		}
		return out, nil
	}
	return nil, fmt.Errorf("terminal API missing from wire catalog")
}

func (*Creator) Flavors() map[string]session.CreatorFlavor {
	var unset any = false
	env := &jsonschema.Schema{Type: "object", AdditionalProperties: &jsonschema.Schema{
		AnyOf: []*jsonschema.Schema{{Types: []string{"string", "number", "null"}}, {Const: &unset}},
	}}
	options := netapi.MustSchema[ShellOptions](netapi.SchemaFor[EnvVars](env))
	options.Required = nil
	schema, err := json.Marshal(options)
	if err != nil {
		panic(err)
	}
	return map[string]session.CreatorFlavor{"shell": {
		Title: "Shell", Description: "A terminal that runs the user's shell, or a command you choose.", Spec: schema,
	}}
}

func (c *Creator) Create(flavor string, raw json.RawMessage, forwardedAgent func() string) (*exec.Cmd, ShellOptions, string, error) {
	return c.create(flavor, raw, nil, forwardedAgent)
}

func (c *Creator) Restore(flavor string, raw json.RawMessage, size ResizeReq, forwardedAgent func() string) (*exec.Cmd, ShellOptions, string, error) {
	return c.create(flavor, raw, &size, forwardedAgent)
}

func (c *Creator) RestoreServerTerminal(flavor string, raw json.RawMessage, cwd string, cols, rows int) (*exec.Cmd, ShellOptions, string, error) {
	var options ShellOptions
	if flavor != ShellFlavor {
		return nil, options, "", fmt.Errorf("unsupported terminal flavor %q", flavor)
	}
	if len(raw) != 0 {
		if err := json.Unmarshal(raw, &options); err != nil {
			return nil, options, "", err
		}
	}
	options.Command, options.Args, options.InitialInput = nil, nil, ""
	explicitCommand := options.Shell == "none"
	if explicitCommand {
		options.Shell = ""
	}
	if cwd != "" {
		options.CWD = cwd
	}
	if cols > 0 && rows > 0 {
		options.Size = &ResizeReq{Columns: uint32(cols), Rows: uint32(rows)}
	}
	cmd, home, err := c.command(options, nil)
	if explicitCommand {
		options.Shell = "none"
	}
	return cmd, options, home, err
}

func (c *Creator) create(flavor string, raw json.RawMessage, restoredSize *ResizeReq, forwardedAgent func() string) (*exec.Cmd, ShellOptions, string, error) {
	var options ShellOptions
	if flavor != ShellFlavor {
		return nil, options, "", fmt.Errorf("unsupported terminal flavor %q", flavor)
	}
	if len(raw) != 0 {
		if err := json.Unmarshal(raw, &options); err != nil {
			return nil, options, "", err
		}
	}
	if restoredSize != nil {
		options = restoreOptions(options, *restoredSize)
	}
	cmd, home, err := c.command(options, forwardedAgent)
	return cmd, options, home, err
}

func restoreOptions(options ShellOptions, size ResizeReq) ShellOptions {
	options.InitialInput = ""
	options.Size = &size
	return options
}

func (c *Creator) command(options ShellOptions, forwardedAgent func() string) (*exec.Cmd, string, error) {
	if err := options.Validate(); err != nil {
		return nil, "", &netapi.InvalidRequestError{Err: err}
	}
	argv, err := options.CommandLine(defaultLoginShell())
	if err != nil {
		return nil, "", &netapi.InvalidRequestError{Err: err}
	}
	executable, err := ResolveExecutable(argv[0])
	if err != nil {
		return nil, "", err
	}
	cmd := exec.Command(executable, argv[1:]...)
	cmd.Args[0] = argv[0]
	home, _ := os.UserHomeDir()
	cmd.Dir = options.ShellDir(home)
	cmd.Env = cmd.Environ()
	if env, err := etcenv.Fill(cmd.Env, ""); err == nil {
		cmd.Env = env
	} else if c.ResumeLogger != nil {
		c.ResumeLogger.Warn("could not read system environment", "error", err)
	}
	if forwardedAgent != nil {
		if agent := forwardedAgent(); agent != "" {
			cmd.Env = append(cmd.Env, "SSH_AUTH_SOCK="+agent)
		}
	}
	cmd.Env, err = options.Env.Apply(cmd.Env)
	if err != nil {
		return nil, "", &netapi.InvalidRequestError{Err: err}
	}
	cmd.Env = prependPath(cmd.Env, options.PathPrepend)
	cmd.Env = c.exposeRexExecutable(cmd.Env)
	cmd.Env = FillSystemEnv(cmd.Env, c.term.Decide(home, os.Getenv("SPOT_TERM")).Name)
	cmd.Env = locale.Env(cmd.Env)
	cmd.Env = slices.DeleteFunc(cmd.Env, func(entry string) bool {
		return strings.HasPrefix(entry, "PWD=")
	})
	if cmd.Dir != "" {
		cmd.Env = append(cmd.Env, "PWD="+cmd.Dir)
	}
	return cmd, ChildHome(cmd.Env, home), nil
}

func (c *Creator) exposeRexExecutable(env []string) []string {
	if !filepath.IsAbs(c.RexExecutable) {
		return env
	}
	dir := filepath.Dir(c.RexExecutable)
	env = setEnv(env, "SPOT_BIN_DIR", EnvValue{Value: dir})
	for _, entry := range env {
		if path, ok := strings.CutPrefix(entry, "PATH="); ok && slices.Contains(filepath.SplitList(path), dir) {
			return env
		}
	}
	return prependPath(env, []string{dir})
}

func prependPath(env, dirs []string) []string {
	if len(dirs) == 0 {
		return env
	}
	path := strings.Join(dirs, string(os.PathListSeparator))
	for i := len(env) - 1; i >= 0; i-- {
		if current, ok := strings.CutPrefix(env[i], "PATH="); ok {
			if current != "" {
				path += string(os.PathListSeparator) + current
			}
			break
		}
	}
	return setEnv(env, "PATH", EnvValue{Value: path})
}

type ShellOptions struct {
	Command      []string   `json:"command"`
	Args         []string   `json:"args"`
	Env          EnvVars    `json:"env"`
	CWD          string     `json:"cwd"`
	PathPrepend  []string   `json:"path_prepend"`
	Shell        string     `json:"shell"`
	Interactive  bool       `json:"interactive"`
	Size         *ResizeReq `json:"size"`
	Login        *bool      `json:"login"`
	Theme        Theme      `json:"theme"`
	InitialInput string     `json:"initial_input"`
}

func (o ShellOptions) CommandLine(defaultShell string) ([]string, error) {
	shell := strings.TrimSpace(o.Shell)
	if shell == "none" {
		return o.child()
	}
	if shell == "" {
		shell = defaultShell
	}
	if shell == "" {
		shell = fallbackLoginShell()
	}
	return o.shellCommand(shell)
}

func (o ShellOptions) child() ([]string, error) {
	if len(o.Command) == 0 {
		return nil, fmt.Errorf("terminal command is required when shell is none")
	}
	return o.Command, nil
}

func ChildHome(env []string, fallback string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if value, ok := strings.CutPrefix(env[i], "HOME="); ok {
			if value != "" {
				return value
			}
			break
		}
	}
	return fallback
}

func (o ShellOptions) Validate() error {
	if len(o.Command) != 0 && len(o.Args) != 0 {
		return fmt.Errorf("command and args are mutually exclusive")
	}
	if o.Interactive && (len(o.Command) == 0 || strings.TrimSpace(o.Shell) == "none") {
		return fmt.Errorf("interactive requires a command run through a shell")
	}
	if err := o.Env.validate(); err != nil {
		return err
	}
	if _, err := o.Theme.Sequence(); err != nil {
		return err
	}
	if o.Size != nil {
		return o.Size.Validate()
	}
	return nil
}

func (o ShellOptions) ShellDir(home string) string {
	if o.CWD != "" && checkWorkDir(o.CWD) == nil {
		return o.CWD
	}
	if home != "" && checkWorkDir(home) == nil {
		return home
	}
	return ""
}

func checkWorkDir(dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("not a directory")
	}
	return nil
}
