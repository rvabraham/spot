package sessionapi

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type Descriptor struct {
	Local           bool            `json:"local,omitempty"`
	Name            string          `json:"name"`
	Description     string          `json:"description"`
	ValidationNotes []string        `json:"validation_notes,omitempty"`
	Input           json.RawMessage `json:"input_schema"`
	Args            json.RawMessage `json:"args_schema"`
	Output          json.RawMessage `json:"output_schema"`
	Actions         json.RawMessage `json:"actions,omitempty"`
	Invoke          struct {
		Method string `json:"method"`
	} `json:"invoke"`
}

func DescribeBlock(record session.Record, id apitypes.BlockID, catalogs []BlockCatalog) (any, error) {
	block, ok := BlockInfo(record, id)
	if !ok {
		return nil, session.ErrBlockNotFound
	}
	type methodInfo struct {
		Description string          `json:"description,omitempty"`
		Input       json.RawMessage `json:"input_schema,omitempty"`
		Output      json.RawMessage `json:"output_schema,omitempty"`
		Actions     json.RawMessage `json:"actions,omitempty"`
	}
	methods := make(map[string]methodInfo)
	for _, catalog := range catalogs {
		if catalog.Creator == block.Creator {
			for _, desc := range catalog.Methods {
				methods[desc.Name] = methodInfo{desc.Description, desc.Args, desc.Output, desc.Actions}
			}
		}
	}
	return struct {
		Block BlockView      `json:"block"`
		API   map[string]any `json:"api"`
	}{block, map[string]any{"methods": methods}}, nil
}

func BlockInfo(record session.Record, id apitypes.BlockID) (BlockView, bool) {
	blocks := ListBlocks(record)
	for _, block := range blocks {
		if block.ID == id {
			return block, true
		}
	}
	return BlockView{}, false
}

type BlockCatalog struct {
	Creator string       `json:"creator"`
	Flavors []string     `json:"flavors"`
	Methods []Descriptor `json:"methods"`
}

func DescribeHelp(raw []byte, names []string) (any, error) {
	var schema struct {
		HTTP    json.RawMessage   `json:"http"`
		Methods []json.RawMessage `json:"methods"`
		Blocks  []json.RawMessage `json:"block_types"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		return nil, err
	}
	schema.Blocks = slices.DeleteFunc(schema.Blocks, func(raw json.RawMessage) bool {
		var block struct {
			Creator string `json:"creator"`
		}
		return json.Unmarshal(raw, &block) != nil || !slices.Contains(names, block.Creator)
	})
	schema.Methods = sessionHelpMethods(schema.Methods)
	return schema, nil
}

func sessionHelpMethods(methods []json.RawMessage) []json.RawMessage {
	return slices.DeleteFunc(methods, func(raw json.RawMessage) bool {
		var method struct {
			Name string `json:"name"`
		}
		return json.Unmarshal(raw, &method) != nil || !(strings.HasPrefix(method.Name, "block.") ||
			strings.HasPrefix(method.Name, "session.") && !slices.Contains([]string{"session.attach_all", "session.bootstrap", "session.create", "session.destroy", "session.list", "session.move", "session.transfer_window"}, method.Name))
	})
}

// ? The wire catalog contains flavor IDs and methods, not native creator prose.
func ListBlockCreators(blocks []BlockCatalog, creators []*session.Creator) any {
	items := make([]map[string]any, 0, len(creators))
	for _, creator := range creators {
		name := creator.Name()
		info := creator.Describe()
		metadata := creator.Flavors()
		flavors := []map[string]any{}
		methods := map[string]any{}
		for _, block := range blocks {
			if block.Creator != name {
				continue
			}
			for _, flavor := range block.Flavors {
				short, _ := strings.CutPrefix(flavor, name+".")
				description := map[string]any{"name": short, "flavor": flavor, "title": short, "description": ""}
				if supplied, ok := metadata[short]; ok {
					description["title"], description["description"] = supplied.Title, supplied.Description
					if len(supplied.Spec) > 0 {
						description["options_schema"] = supplied.Spec
					}
				}
				flavors = append(flavors, description)
			}
			for _, method := range block.Methods {
				info := map[string]any{"description": method.Description, "input_schema": method.Args, "output_schema": method.Output}
				if len(method.Actions) > 0 {
					info["actions"] = method.Actions
				}
				methods[method.Name] = info
			}
		}
		if info.Title == "" {
			info.Title = name
		}
		items = append(items, map[string]any{"name": name, "title": info.Title, "description": info.Description, "flavors": flavors, "api": map[string]any{"methods": methods}})
	}
	return map[string]any{"creators": items}
}
