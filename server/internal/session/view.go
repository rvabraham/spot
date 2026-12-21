package session

import (
	"github.com/rvabraham/spot/server/internal/layout"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

// ? The fixture keeps view state in the same value types as the persisted records.
func (s *Session) View() Record {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.recordLocked()
}

func layoutNode(tree *paneTree, ids map[layout.SplitID]apitypes.SplitID) *NodeRecord {
	return nodeRecord(tree, ids)
}
