package cli

import (
	"encoding/json"
	"os"

	"github.com/spf13/cobra"
)

func (t *endpoint) clientQuery() string {
	if t.client != "" {
		return t.client
	}
	if t.envDescribesServer() {
		return os.Getenv("SPOT_CLIENT")
	}
	return ""
}

func (t *endpoint) completeClient(cmd *cobra.Command, _ []string, prefix string) ([]string, cobra.ShellCompDirective) {
	request, _ := json.Marshal(map[string]any{
		"kinds": []string{"client"}, "prefix": prefix, "context": t.targetContext(),
	})
	// ? The fixture's request helper manages its own control connection.
	raw, err := t.callAPIMethod(cmd, "", "target.complete", request)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	var reply struct {
		Completions []struct {
			Value  string `json:"value"`
			Target struct {
				Where string `json:"where"`
			} `json:"target"`
		} `json:"completions"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	values := make([]string, 0, len(reply.Completions))
	for _, c := range reply.Completions {
		if c.Target.Where != "cli" {
			values = append(values, c.Value+"\t")
		}
	}
	return values, cobra.ShellCompDirectiveNoFileComp
}
