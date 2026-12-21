package loginbroker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/tailscale/hujson"
)

type sessionAccountKey struct{}

func SessionContext(ctx context.Context, account string) context.Context {
	return context.WithValue(ctx, sessionAccountKey{}, account)
}

func SessionAccount(ctx context.Context) string {
	account, _ := ctx.Value(sessionAccountKey{}).(string)
	return account
}

type Options struct {
	Socket, RuntimeRoot, Policy, PAMService string
	DisablePAM                              bool
	AllowAnonymous                          bool
	ExtraListeners                          []string
	TailscaledSocket                        string
}

const AnonymousRemoteHeader = "X-Spot-Login-Anonymous-Remote"
const TailnetIdentityHeader = "X-Spot-Login-Tailnet-Identity"

type TailnetIdentity struct {
	LoginName, Node, Remote, Listener string
	UserID                            int64
	Tags                              []string
}

func (id TailnetIdentity) selectors() []string {
	if len(id.Tags) == 0 {
		return []string{"tailscale:" + id.LoginName, "identified"}
	}
	selectors := make([]string, 0, len(id.Tags)+1)
	for _, tag := range id.Tags {
		selectors = append(selectors, "tailscale:"+tag)
	}
	return append(selectors, "identified")
}

func (id TailnetIdentity) display() string {
	if len(id.Tags) > 0 {
		return id.Tags[0]
	}
	return id.LoginName
}

type accountRule struct {
	Principals []string `json:"principals"`
}

type policy struct {
	Version  int                    `json:"version"`
	Accounts map[string]accountRule `json:"accounts"`
	Defaults map[string]string      `json:"defaults"`
}

func readPolicy(path string) (policy, error) {
	var p policy
	raw, err := os.ReadFile(path)
	if err != nil {
		return p, err
	}
	raw, err = hujson.Standardize(raw)
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return p, err
	}
	if p.Version != 1 {
		return p, fmt.Errorf("unsupported accounts policy version %d", p.Version)
	}
	return p, nil
}

func (p policy) allows(name string, callerUID, accountUID int) bool {
	if callerUID < 0 {
		return accountUID != 0 && name != "root" && slices.Contains(p.Accounts[name].Principals, "anonymous")
	}
	return p.allowsIdentified(name, accountUID, []string{fmt.Sprintf("peer:%d", callerUID), "identified"})
}

func (p policy) allowsIdentified(name string, accountUID int, selectors []string) bool {
	match := func(rule accountRule) bool {
		return slices.ContainsFunc(selectors, func(selector string) bool { return slices.Contains(rule.Principals, selector) })
	}
	return match(p.Accounts[name]) || accountUID >= 1000 && name != "root" && match(p.Accounts["*"])
}

func (p policy) selectAccount(name string, uid int) (string, error) {
	if uid < 0 {
		return p.selectByPrincipal(name, []string{"anonymous"})
	}
	return p.selectByPrincipal(name, []string{fmt.Sprintf("peer:%d", uid), "identified"})
}

func (p policy) selectByPrincipal(name string, selectors []string) (string, error) {
	for _, selector := range selectors {
		if name != "" {
			break
		}
		name = p.Defaults[selector]
	}
	if name == "" || name == "*" {
		return "", errors.New("caller is not allowed to use the selected account")
	}
	return name, nil
}
