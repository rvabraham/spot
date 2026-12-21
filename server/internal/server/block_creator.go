package server

import (
	"context"
	"encoding/json"
	"maps"
	"slices"

	"github.com/rvabraham/spot/server/internal/session"
)

type BlockCreatorListInput struct{}

type BlockCreatorListOutput struct {
	Creators []ListedBlockCreator `json:"creators"`
}

type ListedBlockCreator struct {
	Name        string                       `json:"name"`
	Title       string                       `json:"title"`
	Description string                       `json:"description"`
	HostID      string                       `json:"host_id,omitempty"`
	Flavors     []ListedBlockFlavor          `json:"flavors"`
	API         session.CreatorAPIDescriptor `json:"api"`
}

type ListedBlockFlavor struct {
	Name          string          `json:"name"`
	Flavor        string          `json:"flavor"`
	Title         string          `json:"title"`
	Description   string          `json:"description"`
	OptionsSchema json.RawMessage `json:"options_schema,omitempty"`
}

// ? The fixture uses explicitly configured creators rather than adding native defaults.
func (c Config) creators() map[string]*session.Creator {
	creators := make(map[string]*session.Creator, len(c.Creators))
	for _, creator := range c.Creators {
		if creator != nil {
			creators[creator.Name()] = creator
		}
	}
	return creators
}

func cloneCreators(creators map[string]*session.Creator) map[string]*session.Creator {
	return maps.Clone(creators)
}

func (s *Server) registerBlockCreators() {
	s.router.methods["block_creator.list"] = apiMethod{handler: typedHandler(s.blockCreatorList)}
}

func (s *Server) blockCreatorList(_ context.Context, _ BlockCreatorListInput) (BlockCreatorListOutput, error) {
	var out BlockCreatorListOutput
	for _, name := range slices.Sorted(maps.Keys(s.creatorCache)) {
		creator := s.creatorCache[name]
		info := creator.Describe()
		entry := ListedBlockCreator{Name: name, Title: info.Title, Description: info.Description, HostID: info.HostID, API: creator.DescribeAPI()}
		if entry.API == nil {
			entry.API = session.CreatorAPIDescriptor{}
		}
		flavors := creator.Flavors()
		for _, short := range slices.Sorted(maps.Keys(flavors)) {
			flavor := flavors[short]
			entry.Flavors = append(entry.Flavors, ListedBlockFlavor{
				Name: short, Flavor: name + "." + short, Title: flavor.Title,
				Description: flavor.Description, OptionsSchema: flavor.Spec,
			})
		}
		out.Creators = append(out.Creators, entry)
	}
	return out, nil
}
