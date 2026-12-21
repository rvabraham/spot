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

func DescribeBlock(record session.Record, id apitypes.BlockID, catalogs []BlockCatalog, presentation ...BlockPresentation) (any, error) {
	block, ok := BlockInfo(record, id, presentation...)
	if !ok {
		return nil, session.ErrBlockNotFound
	}
	api := map[string]any{"methods": map[string]blockMethodInfo{}}
	for _, catalog := range catalogs {
		if catalog.Creator == block.Creator {
			api = catalog.api()
			break
		}
	}
	return struct {
		Block BlockView      `json:"block"`
		API   map[string]any `json:"api"`
	}{block, api}, nil
}

func BlockInfo(record session.Record, id apitypes.BlockID, presentation ...BlockPresentation) (BlockView, bool) {
	blocks := ListBlocks(record, presentation...)
	for _, block := range blocks {
		if block.ID == id {
			return block, true
		}
	}
	return BlockView{}, false
}

type BlockCatalog struct {
	Creator string          `json:"creator"`
	Flavors []string        `json:"flavors"`
	Methods []Descriptor    `json:"methods"`
	Events  json.RawMessage `json:"events,omitempty"`
}

type blockMethodInfo struct {
	Description string          `json:"description,omitempty"`
	Input       json.RawMessage `json:"input_schema,omitempty"`
	Output      json.RawMessage `json:"output_schema,omitempty"`
	Actions     json.RawMessage `json:"actions,omitempty"`
}

func (b BlockCatalog) api() map[string]any {
	methods := make(map[string]blockMethodInfo, len(b.Methods))
	for _, desc := range b.Methods {
		methods[desc.Name] = blockMethodInfo{desc.Description, desc.Args, desc.Output, desc.Actions}
	}
	result := map[string]any{"methods": methods}
	if len(b.Events) != 0 {
		result["events"] = b.Events
	}
	return result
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
func ListBlockCreators(blocks []BlockCatalog, creators []*session.Creator, details map[string]CreatorDetails, hostID string) map[string][]map[string]any {
	items := make([]map[string]any, 0, len(creators))
	for _, creator := range creators {
		name := creator.Name()
		info := creator.Describe()
		metadata := creator.Flavors()
		flavors := []map[string]any{}
		api := map[string]any{"methods": map[string]blockMethodInfo{}}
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
			api = block.api()
		}
		if info.Title == "" {
			info.Title = name
		}
		item := map[string]any{"name": name, "title": info.Title, "description": info.Description, "flavors": flavors, "api": api}
		if detail, ok := details[name]; ok {
			item["title"], item["description"], item["flavors"] = detail.Title, detail.Description, detail.Flavors
			item["host_id"] = hostID
		}
		items = append(items, item)
	}
	return map[string][]map[string]any{"creators": items}
}

type CreatorDetails struct {
	Title       string         `json:"title"`
	Description string         `json:"description"`
	Flavors     []FlavorDetail `json:"flavors"`
}

type FlavorDetail struct {
	Name        string          `json:"name"`
	Flavor      string          `json:"flavor"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	Options     json.RawMessage `json:"options_schema,omitempty"`
	UI          []string        `json:"ui,omitempty"`
	Drag        bool            `json:"drag,omitempty"`
	Drop        []string        `json:"drop,omitempty"`
}
