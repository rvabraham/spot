package resumerules

import "github.com/rvabraham/spot/server/internal/programresume/trust"

type Set struct {
	Policy *trust.Policy
}

func (s Set) CanDetect() bool {
	return s.Policy.CanDetect()
}

func (s Set) Detect(command []string, executable, dir string) (string, []string) {
	return s.Policy.Detect(command, executable, dir)
}

func (s Set) CheckSaved(name string, command []string, dir string) []string {
	return s.Policy.CheckSaved(name, command, dir)
}

func (s Set) CheckSavedDetected(name string, command []string, dir string) []string {
	return s.Policy.CheckSavedDetected(name, command, dir)
}
