package session

import (
	"strings"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

func normalizeLabel(label apitypes.Label) (apitypes.Label, error) {
	normalized, err := apitypes.NormalizeLabel(label)
	if err != nil {
		return "", asValidationError(err)
	}
	return normalized, nil
}

// arm64: 0x1006d1af0, 0x1006d1b60, 0x1006d1bd0.
func defaultSessionLabel(id apitypes.SessionID) apitypes.Label {
	return apitypes.Label("Session " + shortLabelID(id.String()))
}

func defaultWindowLabel(id apitypes.WindowID) apitypes.Label {
	return apitypes.Label("Window " + shortLabelID(id.String()))
}

func (s *Session) defaultBlockLabel(id apitypes.BlockID, flavor string) apitypes.Label {
	if s.flavorBlockLabels {
		if _, name, ok := splitQualifiedFlavor(flavor); ok {
			return apitypes.Label(name)
		}
	}
	return apitypes.Label("Block " + shortLabelID(id.String()))
}

// arm64: 0x1006d1c40. Cut is byte-oriented, as is the trailing slice.
func shortLabelID(id string) string {
	if _, suffix, found := strings.Cut(id, ":"); found {
		id = suffix
	}
	if len(id) > 8 {
		id = id[len(id)-8:]
	}
	return id
}
