package http

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type revisionTooLowError struct {
	method          string
	since, revision int
}

func (e *revisionTooLowError) Error() string {
	return fmt.Sprintf("%s requires revision %d (negotiated %d)", e.method, e.since, e.revision)
}

func (*revisionTooLowError) ErrorCode() apitypes.ErrorCode { return "revision_too_low" }

// ? Use explicit compatibility rules; native compiled change chains are not available.
type RevisionChange struct {
	Since           int
	UpgradeRequest  func(json.RawMessage) (json.RawMessage, error)
	DowngradeResult func(any) (any, error)
}

type revisionHandler struct {
	method   string
	revision int
	change   RevisionChange
	next     Method
}

func (h revisionHandler) ServeAPI(ctx context.Context, raw json.RawMessage) (any, error) {
	raw, err := h.upgradeRequest(raw)
	if err != nil {
		return nil, err
	}
	result, err := h.next(ctx, raw)
	if err != nil {
		return nil, err
	}
	return h.downgradeResult(result)
}

func (h revisionHandler) upgradeRequest(raw json.RawMessage) (json.RawMessage, error) {
	if h.revision >= h.change.Since {
		return raw, nil
	}
	if h.change.UpgradeRequest != nil {
		return h.change.UpgradeRequest(raw)
	}
	return nil, &revisionTooLowError{h.method, h.change.Since, h.revision}
}

func (h revisionHandler) downgradeResult(result any) (any, error) {
	if h.revision < h.change.Since && h.change.DowngradeResult != nil {
		return h.change.DowngradeResult(result)
	}
	return result, nil
}
