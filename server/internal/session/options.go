package session

import (
	"context"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

func WithSnapshotDecoder(decode func(context.Context, []byte) error) Option {
	return func(s *Session) error { s.decodeSnapshot = decode; return nil }
}

type Option func(*Session) error

func WithFlavorBlockLabels() Option {
	return func(s *Session) error {
		s.flavorBlockLabels = true
		return nil
	}
}

func WithBlockCheckpoint(checkpoint func(*Block)) Option {
	return func(s *Session) error {
		s.blockCheckpoint = checkpoint
		return nil
	}
}

// ? Register clean block creators before restoring their records.
func WithCreator(name string, factory BlockFactory) Option {
	return func(s *Session) error { return s.RegisterCreator(name, factory) }
}

// ? The fixture accepts preconfigured local factories instead of SDK creators.
func WithCreators(creators ...*Creator) Option {
	return func(s *Session) error {
		for _, creator := range creators {
			if creator == nil || !creatorNamePattern.MatchString(creator.name) || creator.factory == nil {
				return validationErrorf("invalid creator")
			}
			entry := &Creator{name: creator.name, factory: creator.factory, restore: creator.restore, info: creator.Describe(), flavors: creator.Flavors(), api: creator.DescribeAPI()}
			if err := s.commitCreatorRegistration(entry); err != nil {
				return err
			}
		}
		return nil
	}
}

func WithBlockLimiter(limiter *BlockLimiter) Option {
	return func(s *Session) error {
		s.blockLimiter = limiter
		return nil
	}
}

func WithMaxPanesPerWindow(limit int) Option {
	return func(s *Session) error {
		s.maxPanesPerWindow = max(0, limit)
		return nil
	}
}

func WithMaxWindowsPerSession(limit int) Option {
	return func(s *Session) error {
		s.maxWindowsPerSession = max(0, limit)
		return nil
	}
}

func WithSessionLabel(label apitypes.Label) Option {
	return func(s *Session) error {
		normalized, err := normalizeLabel(label)
		if err != nil {
			return err
		}
		if !normalized.IsZero() {
			s.label = normalized
		}
		return nil
	}
}

func WithDefaultSessionLabel(label apitypes.Label) Option {
	return func(s *Session) error {
		s.label, s.defaultLabel = label, label
		return nil
	}
}
