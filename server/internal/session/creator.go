package session

import (
	"encoding/json"
	"iter"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// ? Use JSON schema payloads in place of the native SDK schema types.
type Creator struct {
	name    string
	factory BlockFactory
	restore BlockFactory
	info    CreatorInfo
	flavors map[string]CreatorFlavor
	api     CreatorAPIDescriptor
}

func (c *Creator) WithRestore(restore BlockFactory) *Creator {
	copy := *c
	copy.restore = restore
	return &copy
}

type CreatorInfo struct{ Title, Description, HostID string }
type CreatorFlavor struct {
	Title, Description string
	Spec               json.RawMessage
}
type CreatorAPIDescriptor map[string]json.RawMessage

func NewCreator(name string, factory BlockFactory, info CreatorInfo, flavors map[string]CreatorFlavor, api CreatorAPIDescriptor) *Creator {
	c := &Creator{name: name, factory: factory, info: info, flavors: flavors, api: api}
	c.flavors = c.Flavors()
	c.api = c.DescribeAPI()
	return c
}

func (c *Creator) Name() string          { return c.name }
func (c *Creator) Describe() CreatorInfo { return c.info }
func (c *Creator) Flavors() map[string]CreatorFlavor {
	out := maps.Clone(c.flavors)
	for name, flavor := range out {
		flavor.Spec = slices.Clone(flavor.Spec)
		out[name] = flavor
	}
	return out
}

func (c *Creator) DescribeAPI() CreatorAPIDescriptor { return cloneCreatorAPIDescriptor(c.api) }

func cloneCreatorAPIDescriptor(api CreatorAPIDescriptor) CreatorAPIDescriptor {
	out := maps.Clone(api)
	for method, schema := range out {
		out[method] = slices.Clone(schema)
	}
	return out
}

func (s *Session) creatorsSnapshot() []*Creator {
	s.mu.RLock()
	defer s.mu.RUnlock()
	creators := make([]*Creator, 0, len(s.creators))
	for _, name := range slices.Sorted(maps.Keys(s.creators)) {
		creators = append(creators, s.creators[name])
	}
	return creators
}

func (s *Session) Creators() iter.Seq[*Creator] { return slices.Values(s.creatorsSnapshot()) }

func (s *Session) CreatorNames() []string {
	var names []string
	for creator := range s.Creators() {
		names = append(names, creator.Name())
	}
	return names
}

var (
	creatorNamePattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*$`)
	flavorNamePattern  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)
)

func splitQualifiedFlavor(qualified string) (creator, flavor string, ok bool) {
	index := strings.LastIndexByte(qualified, '.')
	if index < 1 || index == len(qualified)-1 {
		return "", "", false
	}
	creator, flavor = qualified[:index], qualified[index+1:]
	if !creatorNamePattern.MatchString(creator) || !flavorNamePattern.MatchString(flavor) {
		return "", "", false
	}
	return creator, flavor, true
}
