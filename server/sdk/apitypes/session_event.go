package apitypes

import "encoding/json"

// ? Only the payloads used by the reconstructed session paths are present.
type SessionEventPayload interface {
	sessionEvent()
}

type ActiveWindowChanged struct {
	WindowID WindowID
}

type SessionLabelChanged struct {
	Label Label
}

type SessionViewChanged struct {
	Revision uint64
}

type BlockAvailability struct {
	State   string `json:"state"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

type BlockAvailabilityChanged struct {
	BlockID      BlockID
	Availability *BlockAvailability
}

type BlockClientConnected struct {
	ClientID string
}

type WindowClosed struct {
	WindowID WindowID
}

type BlockClosed struct {
	BlockID BlockID
}

type BlockEvent struct {
	BlockID BlockID
	Creator string
	Kind    string
	Payload json.RawMessage
}

type BlockOwnerChanged struct {
	BlockID BlockID
	Owner   string
}

type WindowCreated struct {
	WindowID WindowID
	Label    Label
}

type WindowLabelChanged struct {
	WindowID WindowID
	Label    Label
}

func (ActiveWindowChanged) sessionEvent()      {}
func (SessionLabelChanged) sessionEvent()      {}
func (SessionViewChanged) sessionEvent()       {}
func (BlockAvailabilityChanged) sessionEvent() {}
func (BlockClientConnected) sessionEvent()     {}
func (WindowClosed) sessionEvent()             {}
func (BlockClosed) sessionEvent()              {}
func (BlockEvent) sessionEvent()               {}
func (BlockOwnerChanged) sessionEvent()        {}
func (WindowCreated) sessionEvent()            {}
func (WindowLabelChanged) sessionEvent()       {}
