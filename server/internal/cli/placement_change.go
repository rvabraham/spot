package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

func (t *endpoint) changePlacement(cmd *cobra.Command, method string, args map[string]any) error {
	data, err := json.Marshal(args)
	if err != nil {
		return err
	}
	_, err = t.callAPIMethod(cmd, "", method, data)
	return err
}

type placementBlock struct {
	ID       string `json:"block_id"`
	Label    string `json:"label"`
	WindowID string `json:"window_id"`
	Creator  string `json:"creator_name"`
}

type placementWindow struct {
	ID      string `json:"window_id"`
	Label   string `json:"label"`
	Focused string `json:"focused_block_id"`
}

type placementView struct {
	Active  string            `json:"active_window_id"`
	Windows []placementWindow `json:"windows"`
}

type placementLookup struct {
	endpoint *endpoint
	cmd      *cobra.Command
	session  string
	view     *placementView
	blocks   *[]placementBlock
}

func (l *placementLookup) read(method string, out any) error {
	args, err := json.Marshal(map[string]string{"session_id": l.session})
	if err != nil {
		return err
	}
	reply, err := l.endpoint.callAPIMethod(l.cmd, "", method, args)
	if err != nil {
		return err
	}
	return json.Unmarshal(reply, out)
}

func (l *placementLookup) blockList() ([]placementBlock, error) {
	if l.blocks == nil {
		var result struct {
			Blocks []placementBlock `json:"blocks"`
		}
		if err := l.read("session.list_blocks", &result); err != nil {
			return nil, err
		}
		l.blocks = &result.Blocks
	}
	return *l.blocks, nil
}

func (l *placementLookup) loadWindows() error {
	if l.view == nil {
		var view placementView
		if err := l.read("session.view", &view); err != nil {
			return err
		}
		l.view = &view
	}
	return nil
}

func (l *placementLookup) window(selector string) (placementWindow, error) {
	if err := l.loadWindows(); err != nil {
		return placementWindow{}, err
	}
	if selector == "" {
		selector = l.view.Active
		if id := os.Getenv("SPOT_BLOCK"); id != "" {
			blocks, err := l.blockList()
			if err != nil {
				return placementWindow{}, err
			}
			for _, block := range blocks {
				if block.ID == id && block.WindowID != "" {
					selector = block.WindowID
					break
				}
			}
		}
	} else if position, err := strconv.Atoi(selector); err == nil && position > 0 && position <= len(l.view.Windows) {
		return l.view.Windows[position-1], nil
	}
	return matchPlacement(l.view.Windows, selector, func(w placementWindow) (string, string) { return w.ID, w.Label })
}

func (l *placementLookup) block(selector, windowSelector string) (string, error) {
	var window placementWindow
	if windowSelector != "" || selector == "" {
		var err error
		window, err = l.window(windowSelector)
		if err != nil {
			return "", err
		}
	}
	blocks, err := l.blockList()
	if err != nil {
		return "", err
	}
	visible := make([]placementBlock, 0, len(blocks))
	for _, b := range blocks {
		if windowSelector == "" || b.WindowID == window.ID {
			visible = append(visible, b)
		}
	}
	if selector == "" {
		if env := os.Getenv("SPOT_BLOCK"); env != "" {
			for _, b := range visible {
				if b.ID == env {
					return b.ID, nil
				}
			}
		}
		selector = window.Focused
	}
	b, err := matchPlacement(visible, selector, func(b placementBlock) (string, string) { return b.ID, b.Label })
	return b.ID, err
}

func matchPlacement[T any](items []T, selector string, keys func(T) (string, string)) (T, error) {
	var found T
	count := 0
	for _, item := range items {
		id, label := keys(item)
		if selector != "" && selector == id {
			return item, nil
		}
		if selector != "" && (selector == label || strings.HasSuffix(id, selector)) {
			found = item
			count++
		}
	}
	if count == 1 {
		return found, nil
	}
	var zero T
	if count == 0 {
		return zero, &targetError{kind: "placement", result: targetResult{Query: selector, Status: "not_found"}}
	}
	return zero, fmt.Errorf("expected one match for %q, found %d", selector, count)
}
