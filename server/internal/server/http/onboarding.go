package http

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/rvabraham/spot/server/blocks/onboarding"
	"github.com/rvabraham/spot/server/internal/session"
)

func OnboardingCreator() session.Option {
	return func(sess *session.Session) error {
		creator := onboarding.Creator{}
		factory := func(_ context.Context, record session.BlockRecord) (session.BlockImplementation, error) {
			if record.Flavor != onboarding.Name+".onboarding" {
				return nil, errors.New("unsupported onboarding flavor")
			}
			block, err := creator.Create(record.Options)
			if err != nil {
				return nil, err
			}
			block.Emitter(func(state onboarding.State) {
				raw, _ := json.Marshal(state)
				sess.PublishBlockEvent(record.BlockID, onboarding.Name, "step_changed", raw)
			})
			return block, nil
		}
		return session.WithCreators(session.NewCreator(onboarding.Name, factory, creator.Describe(), creator.Flavors(), creator.DescribeAPI()))(sess)
	}
}
