package http

import (
	"context"

	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/internal/sessionapi"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type ownershipTargets struct {
	sessionTarget
	Blocks []apitypes.BlockID `json:"block_ids"`
}

type ownershipResult struct {
	Blocks []session.BlockOwner `json:"blocks"`
}

func (s *SessionControl) addOwnershipMethods(m map[string]Method) {
	m["session.own_block"] = inSession(s, func(ctx context.Context, sess *session.Session, args struct {
		ownershipTargets
		Mode string `json:"mode"`
	}) (any, error) {
		scope, _ := ctx.Value(connectionKey{}).(*connectionScope)
		var id string
		if scope != nil {
			id = scope.id
		}
		out, err := sessionapi.OwnBlock(sess, id, args.Blocks, args.Mode)
		return ownershipResult{out}, err
	})
	m["session.disown_block"] = inSession(s, func(ctx context.Context, sess *session.Session, args ownershipTargets) (any, error) {
		scope, _ := ctx.Value(connectionKey{}).(*connectionScope)
		var id string
		if scope != nil {
			id = scope.id
		}
		out, err := sessionapi.DisownBlock(sess, id, args.Blocks)
		type released struct {
			BlockID apitypes.BlockID `json:"block_id"`
			Owner   *string          `json:"owner,omitempty"`
		}
		blocks := make([]released, 0, len(out))
		for _, r := range out {
			blocks = append(blocks, released{r.BlockID, r.Owner})
		}
		return map[string]any{"blocks": blocks}, err
	})
}
