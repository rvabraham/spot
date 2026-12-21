package server

import (
	"maps"
	"slices"
	"sync"

	"github.com/rvabraham/spot/server/internal/session"
)

type cachedCreator struct {
	creator *session.Creator
	once    sync.Once
	info    session.CreatorInfo
	flavors map[string]session.CreatorFlavor
	api     session.CreatorAPIDescriptor
}

func (c *cachedCreator) load() {
	c.once.Do(func() {
		c.info = c.creator.Describe()
		c.flavors = c.creator.Flavors()
		c.api = c.creator.DescribeAPI()
	})
}

func (c *cachedCreator) Describe() session.CreatorInfo {
	c.load()
	return c.info
}

func (c *cachedCreator) Flavors() map[string]session.CreatorFlavor {
	c.load()
	flavors := maps.Clone(c.flavors)
	for name, flavor := range flavors {
		flavor.Spec = slices.Clone(flavor.Spec)
		flavors[name] = flavor
	}
	return flavors
}

func (c *cachedCreator) DescribeAPI() session.CreatorAPIDescriptor {
	c.load()
	api := maps.Clone(c.api)
	for name, schema := range api {
		api[name] = slices.Clone(schema)
	}
	return api
}
