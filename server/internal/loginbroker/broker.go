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
}

const AnonymousRemoteHeader = "X-Spot-Login-Anonymous-Remote"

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
	peer := fmt.Sprintf("peer:%d", callerUID)
	match := func(rule accountRule) bool {
		return slices.Contains(rule.Principals, peer) || slices.Contains(rule.Principals, "identified")
	}
	return match(p.Accounts[name]) || accountUID >= 1000 && name != "root" && match(p.Accounts["*"])
}

func (p policy) selectAccount(name string, uid int) (string, error) {
	if name == "" && uid < 0 {
		name = p.Defaults["anonymous"]
	} else if name == "" {
		name = p.Defaults[fmt.Sprintf("peer:%d", uid)]
	}
	if name == "" && uid >= 0 {
		name = p.Defaults["identified"]
	}
	if name == "" || name == "*" {
		return "", errors.New("caller is not allowed to use the selected account")
	}
	return name, nil
}
