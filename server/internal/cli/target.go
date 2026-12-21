package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode"

	"github.com/spf13/cobra"
)

type scopeOptions struct {
	session string
	window  string
}

func scopeFlags(cmd *cobra.Command, scope *scopeOptions) {
	cmd.Flags().StringVarP(&scope.session, "session", "s", "", "use session SESSION")
}

func blockScopeFlags(cmd *cobra.Command, scope *scopeOptions) {
	scopeFlags(cmd, scope)
	cmd.Flags().StringVarP(&scope.window, "window", "w", "", "use window WINDOW")
}

func (scope scopeOptions) validate() error {
	if scope.session != "" {
		if err := checkTarget(scope.session); err != nil {
			return fmt.Errorf("invalid session scope: %w", err)
		}
	}
	if scope.window != "" {
		if err := checkTarget(scope.window); err != nil {
			return fmt.Errorf("invalid window scope: %w", err)
		}
	}
	return nil
}

func checkTarget(query string) error {
	if strings.TrimSpace(query) == "" {
		return errors.New("target must not be empty")
	}
	if strings.ContainsFunc(query, unicode.IsControl) {
		return fmt.Errorf("target %q contains a control character", query)
	}
	return nil
}

type targetCandidate struct {
	Kind    string `json:"kind"`
	Session string `json:"session_id"`
	Window  string `json:"window_id"`
	Block   string `json:"block_id"`
	Client  string `json:"client_id"`
	Label   string `json:"label"`
}

type targetResult struct {
	Query      string            `json:"query"`
	Status     string            `json:"status"`
	Target     *targetCandidate  `json:"target"`
	Reason     string            `json:"reason"`
	Candidates []targetCandidate `json:"candidates"`
}

type targetError struct {
	kind   string
	result targetResult
}

func (e *targetError) Error() string {
	query := "default"
	if e.result.Query != "" {
		query = fmt.Sprintf("%q", e.result.Query)
	}
	description := "was not resolved"
	switch e.result.Status {
	case "ambiguous":
		description = "is ambiguous"
	case "not_found":
		description = "not found"
	}
	if e.result.Reason != "" {
		description += ": " + e.result.Reason
	}
	return fmt.Sprintf("%s target %s %s", e.kind, query, description)
}

func (e *targetError) ExitStatus() int { return 3 }

type targetCall func(method string, input, out any) error

func (t *endpoint) resolveTargets(call targetCall, scope scopeOptions, kinds, queries []string) ([]targetResult, error) {
	if err := scope.validate(); err != nil {
		return nil, err
	}
	for _, query := range queries {
		if query != "" {
			if err := checkTarget(query); err != nil {
				return nil, err
			}
		}
	}
	payload := map[string]any{"queries": queries, "kinds": kinds, "context": t.targetContext()}
	if scope.session != "" || scope.window != "" {
		payload["scope"] = map[string]string{"session": scope.session, "window": scope.window}
	}
	var result struct {
		Results []targetResult `json:"results"`
	}
	if err := call("target.resolve", payload, &result); err != nil {
		return nil, err
	}
	if len(result.Results) != len(queries) {
		return nil, fmt.Errorf("target resolution returned %d results for %d queries", len(result.Results), len(queries))
	}
	return result.Results, nil
}

func (t *endpoint) resolveTarget(call targetCall, scope scopeOptions, kind, query string) (targetCandidate, error) {
	return t.resolveAnyTarget(call, scope, query, []string{kind})
}

func (t *endpoint) resolveAnyTarget(call targetCall, scope scopeOptions, query string, kinds []string) (targetCandidate, error) {
	results, err := t.resolveTargets(call, scope, kinds, []string{query})
	if err != nil {
		return targetCandidate{}, err
	}
	result := results[0]
	switch result.Status {
	case "resolved":
		if result.Target != nil {
			return *result.Target, nil
		}
		return targetCandidate{}, errors.New("target resolution omitted the resolved target")
	case "ambiguous", "not_found":
		if result.Query == "" {
			result.Query = query
		}
		return targetCandidate{}, &targetError{kind: formatTargetKinds(kinds), result: result}
	default:
		return targetCandidate{}, fmt.Errorf("invalid target status %q", result.Status)
	}
}

func formatTargetKinds(kinds []string) string {
	switch len(kinds) {
	case 0:
		return "unknown"
	case 1:
		return kinds[0]
	case 2:
		return strings.Join(kinds, " or ")
	default:
		return strings.Join(kinds[:len(kinds)-1], ", ") + ", or " + kinds[len(kinds)-1]
	}
}

func (t *endpoint) targetContext() map[string]string {
	ids := make(map[string]string)
	if t.envDescribesServer() {
		for key, env := range map[string]string{"session_id": "SPOT_SESSION", "block_id": "SPOT_BLOCK", "client_id": "SPOT_CLIENT"} {
			if id := os.Getenv(env); id != "" {
				ids[key] = id
			}
		}
	}
	if t.client != "" {
		ids["client_id"] = t.client
	}
	return ids
}

func (t *endpoint) envDescribesServer() bool {
	// ? The fixture accepts explicit URLs, but does not parse native server aliases.
	return t.server == "" || t.server == os.Getenv("SPOT_SERVER") || t.isLinuxPersonalServer()
}
