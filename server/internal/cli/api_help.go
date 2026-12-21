package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	control "github.com/rvabraham/spot/server/internal/server/http"
	"github.com/spf13/cobra"
)

type apiHelp struct {
	Methods []json.RawMessage `json:"methods"`
	Blocks  []struct {
		Methods []json.RawMessage `json:"methods"`
	} `json:"block_types"`
}

func (t *endpoint) fetchAPIHelp(cmd *cobra.Command) (json.RawMessage, map[string]json.RawMessage, error) {
	if strings.HasPrefix(t.serverEndpoint(), "unix://") {
		raw, err := t.callAPIMethod(cmd, "", "help.all", nil)
		if err != nil {
			return nil, nil, err
		}
		return indexAPIHelp(raw)
	}
	endpoint, err := t.url("/api/help")
	if err != nil {
		return nil, nil, err
	}
	if endpoint.Scheme == "ws" {
		endpoint.Scheme = "http"
	} else if endpoint.Scheme == "wss" {
		endpoint.Scheme = "https"
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), t.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, nil, err
	}
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return nil, nil, fmt.Errorf("API help: %s", response.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, 8<<20+1))
	if err != nil {
		return nil, nil, err
	}
	if len(raw) > 8<<20 {
		return nil, nil, errors.New("API help exceeds size limit")
	}
	return indexAPIHelp(raw)
}

func indexAPIHelp(raw json.RawMessage) (json.RawMessage, map[string]json.RawMessage, error) {
	var help apiHelp
	if err := json.Unmarshal(raw, &help); err != nil {
		return nil, nil, err
	}
	methods := append([]json.RawMessage(nil), help.Methods...)
	for _, block := range help.Blocks {
		methods = append(methods, block.Methods...)
	}
	byName := make(map[string]json.RawMessage, len(methods))
	for _, method := range methods {
		var entry control.Descriptor
		if err := json.Unmarshal(method, &entry); err != nil {
			return nil, nil, err
		}
		byName[entry.Invoke.Method] = method
	}
	return raw, byName, nil
}
