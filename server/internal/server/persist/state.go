package persist

import "github.com/rvabraham/spot/server/internal/session"

type StateStore interface {
	Close() error
	Discard() (bool, error)
	Load() ([]*session.Record, error)
	Save(records []session.Record, clean bool) error
}
