package server

type Limits struct {
	Sessions          int
	Blocks            int
	WindowsPerSession int
	PanesPerWindow    int
}

func (l Limits) normalized() Limits {
	return Limits{
		Sessions:          max(0, l.Sessions),
		Blocks:            max(0, l.Blocks),
		WindowsPerSession: max(0, l.WindowsPerSession),
		PanesPerWindow:    max(0, l.PanesPerWindow),
	}
}
