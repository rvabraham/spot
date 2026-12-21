package session

// ? The fixture keeps a session-local close stack, rather than native client-owned undo stacks.
func (s *Session) undoCloseStack() []closedPlacement { return s.undo }

func (s *Session) undoRecordable() bool { return s.state == 0 }

func (s *Session) recordUndo(entry closedPlacement) {
	if s.undoRecordable() {
		s.undo = append(s.undo, entry)
	}
}

func (s *Session) dropUndo() closedPlacement {
	stack := s.undoCloseStack()
	last := len(stack) - 1
	entry := stack[last]
	stack[last] = closedPlacement{}
	s.undo = stack[:last]
	return entry
}
