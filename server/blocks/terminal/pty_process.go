package terminal

import (
	"os"

	"github.com/creack/pty"
)

type PTYProcess struct {
	Reader *PTYReader
	Input  *os.File
	Resize func(*pty.Winsize) error
	Wait   func() error
	Close  func()
}
