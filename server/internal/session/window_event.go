package session

import "github.com/rvabraham/spot/server/sdk/apitypes"

func (s *Session) emitActiveWindowChangedLocked() {
	var id apitypes.WindowID
	if s.active >= 0 && s.active < len(s.windows) {
		if w := s.windows[s.active]; w != nil {
			id = w.ID()
		}
	}
	if s.publishedActiveWindowID == id {
		return
	}
	s.publishedActiveWindowID = id
	if s.state == 0 {
		s.emitToListeners(apitypes.ActiveWindowChanged{WindowID: id})
	}
}
