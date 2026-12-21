package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

type actionRun struct {
	blockSelection
	name, origin, rawArgs string
	asJSON                bool
	scriptOptions
}

func (t *endpoint) newDoCommand() *cobra.Command {
	run := actionRun{}
	var code, listenFor string
	cmd := &cobra.Command{Use: "do (ACTION | SCRIPT | -e CODE) [KEY=VALUE...]", ValidArgsFunction: t.completeDo, Args: func(cmd *cobra.Command, args []string) error {
		if !cmd.Flags().Changed("eval") && len(args) == 0 {
			return commandUsageError(cmd, errors.New("requires an ACTION or a SCRIPT"))
		}
		return nil
	}, RunE: func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("for") {
			var err error
			run.listenFor, err = time.ParseDuration(listenFor)
			if err != nil {
				return commandUsageError(cmd, errors.New(`must be a duration like "30s" or "5m"`))
			}
			if run.listenFor <= 0 {
				return commandUsageError(cmd, errors.New("--for must be greater than zero"))
			}
		}
		if run.allSessions && run.session != "" {
			return commandUsageError(cmd, errors.New("use --all or --session, not both"))
		}
		isScript := t.isScript(args, cmd.Flags().Changed("eval"))
		if cmd.Flags().Changed("action") && (!isScript || cmd.Flags().Changed("eval")) {
			return commandUsageError(cmd, errors.New("--action needs a SCRIPT file"))
		}
		if !isScript {
			for _, flag := range []string{"all", "for", "fail-fast"} {
				if cmd.Flags().Changed(flag) {
					return commandUsageError(cmd, fmt.Errorf("--%s needs a SCRIPT", flag))
				}
			}
		}
		return t.do(cmd, run, code, args)
	}}
	cmd.Flags().StringVarP(&run.session, "session", "s", "", "use session SESSION")
	cmd.Flags().StringVarP(&run.block, "block", "b", "", "use block BLOCK")
	cmd.Flags().StringVar(&run.origin, "origin", "cli", "report the action origin")
	cmd.Flags().StringVar(&run.rawArgs, "args", "", "arguments as a JSON object")
	cmd.Flags().StringVarP(&code, "eval", "e", "", "run CODE as a Lua script")
	cmd.Flags().StringVarP(&run.action, "action", "a", "", "run an action the script defines")
	cmd.Flags().BoolVar(&run.allSessions, "all", false, "listen for events from every session")
	cmd.Flags().StringVar(&listenFor, "for", "", "stop listening for events after DURATION")
	cmd.Flags().BoolVar(&run.failFast, "fail-fast", false, "exit at the first event handler that fails")
	cmd.Flags().BoolVar(&run.asJSON, "json", false, "print the result as JSON")
	return cmd
}

// ? Only script file completion is available in the fixture.
func (t *endpoint) completeDo(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
	if len(args) != 0 || cmd.Flags().Changed("eval") {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return completeScriptFiles(prefix), cobra.ShellCompDirectiveDefault
}

func (t *endpoint) do(cmd *cobra.Command, run actionRun, code string, args []string) error {
	if t.isScript(args, cmd.Flags().Changed("eval")) {
		return t.doScript(cmd, run, code, args)
	}
	run.name = args[0]
	selector := t.clientQuery()
	if routeAction(run.name, selector) {
		return run.runClient(t, cmd, selector, args[1:])
	}
	return run.runBlock(t, cmd, args[1:])
}

// ? The fixture routes by explicit client selector and the block action prefix.
func routeAction(action, selector string) bool {
	return selector != "" && !strings.HasPrefix(action, "com.superlogical.")
}

func (run actionRun) runClient(t *endpoint, cmd *cobra.Command, selector string, pairs []string) error {
	client := targetedClient{t: t, cmd: cmd, selector: selector}
	if err := client.resolve(); err != nil {
		return err
	}
	var err error
	var schema json.RawMessage
	if len(pairs) != 0 && run.rawArgs == "" {
		schema, err = run.methodSchema(t, cmd, client.ID())
		if err != nil {
			return err
		}
	}
	args, err := run.encodeArgs(cmd, schema, pairs)
	if err != nil {
		return err
	}
	params := map[string]any{"action": run.name, "origin": run.origin}
	if args != nil {
		params["args"] = args
	}
	if run.session != "" || run.block != "" {
		if err := run.attach(t, cmd, params); err != nil {
			return err
		}
	}
	raw, err := client.Perform(params)
	if err != nil {
		if cmd.Flags().Changed("timeout") && errors.Is(err, context.DeadlineExceeded) {
			return actionTimeoutError(run.name, t.timeout)
		}
		return requestTooLarge(tooOldError(err, cmd.CommandPath(), "client.perform"), "the arguments")
	}
	return run.printResult(cmd, raw)
}

// ? The fixture sends the target on the action RPC, rather than holding a separate session lease.
func (run actionRun) attach(t *endpoint, cmd *cobra.Command, params map[string]any) error {
	ids, err := t.listSessionIDs(cmd, run.session, false)
	if err != nil {
		return err
	}
	params["session_id"] = ids[0]
	if run.block != "" {
		lookup := placementLookup{endpoint: t, cmd: cmd, session: ids[0]}
		id, err := lookup.block(run.block, "")
		if err != nil {
			return err
		}
		params["block_id"] = id
	}
	return nil
}

func actionTimeoutError(action string, limit time.Duration) error {
	name := "the action"
	if action != "" {
		name = fmt.Sprintf("action %q", action)
	}
	return fmt.Errorf("%s did not finish within --timeout %s. It may be waiting for someone to answer a prompt in a Spot app. Leave out --timeout to wait until it finishes", name, limit)
}

// ? The fixture looks up the schema returned by client.inspect directly.
func (run actionRun) methodSchema(t *endpoint, cmd *cobra.Command, id string) (json.RawMessage, error) {
	payload, _ := json.Marshal(map[string]string{"client_id": id})
	raw, err := t.callAPIMethod(cmd, "", "client.inspect", payload)
	if err != nil {
		return nil, tooOldError(err, cmd.CommandPath(), "client.inspect")
	}
	var info struct {
		Actions []availableAction `json:"actions"`
	}
	if err := json.Unmarshal(raw, &info); err != nil {
		return nil, err
	}
	for _, action := range info.Actions {
		if action.Name == run.name {
			return action.Args, nil
		}
	}
	return nil, nil
}

func (t *endpoint) clientPerform(cmd *cobra.Command, payload json.RawMessage) (json.RawMessage, error) {
	return t.callAPIMethod(cmd, "", "client.perform", payload)
}

func (run actionRun) encodeArgs(cmd *cobra.Command, schema json.RawMessage, pairs []string) (json.RawMessage, error) {
	if cmd.Flags().Changed("args") {
		if len(pairs) != 0 {
			return nil, errors.New("--args conflicts with KEY=VALUE arguments")
		}
		raw, err := readCallArgs(cmd, []string{run.rawArgs})
		if err != nil {
			return nil, err
		}
		if _, err := apiArgs(raw); err != nil {
			return nil, err
		}
		return raw, nil
	}
	return parseActionArgs(schema, pairs)
}

func (run actionRun) runBlock(t *endpoint, cmd *cobra.Command, pairs []string) error {
	if !strings.Contains(run.name, ".") || strings.HasSuffix(run.name, ".lua") {
		return errors.New("fixture do supports block actions and methods only")
	}
	args, err := run.encodeArgs(cmd, nil, pairs)
	if err != nil {
		return err
	}
	ids, err := t.listSessionIDs(cmd, run.session, false)
	if err != nil {
		return err
	}
	params := map[string]any{"session_id": ids[0], "action": run.name, "origin": run.origin}
	if run.block != "" {
		lookup := placementLookup{endpoint: t, cmd: cmd, session: ids[0]}
		block, err := lookup.block(run.block, "")
		if err != nil {
			return err
		}
		params["block_id"] = block
	}
	if args != nil {
		params["args"] = args
	}
	payload, err := json.Marshal(params)
	if err != nil {
		return err
	}
	raw, err := t.callAPIMethod(cmd, ids[0], "client.action", payload)
	if err != nil {
		return requestTooLarge(err, "the arguments")
	}
	return run.printResult(cmd, raw)
}

func (run actionRun) printResult(cmd *cobra.Command, raw json.RawMessage) error {
	var response struct {
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		return err
	}
	if len(response.Result) == 0 {
		return nil
	}
	if !run.asJSON && response.Result[0] == '"' {
		var value string
		if err := json.Unmarshal(response.Result, &value); err != nil {
			return err
		}
		_, err := fmt.Fprintln(cmd.OutOrStdout(), value)
		return err
	}
	_, err := fmt.Fprintln(cmd.OutOrStdout(), string(response.Result))
	return err
}
