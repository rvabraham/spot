package terminal

import (
	"errors"
	"math"
	"os"
	"os/exec"
	"strings"
	"sync"
	"unicode/utf16"
	"unsafe"

	"github.com/creack/pty"
	"github.com/rvabraham/spot/server/sdk/apitypes"
	"golang.org/x/sys/windows"
)

func consoleSize(size *pty.Winsize) (windows.Coord, error) {
	if size.Cols == 0 || size.Rows == 0 || size.Cols > math.MaxInt16 || size.Rows > math.MaxInt16 {
		return windows.Coord{}, errors.New("invalid pseudoconsole dimensions")
	}
	return windows.Coord{X: int16(size.Cols), Y: int16(size.Rows)}, nil
}

func (*Creator) StartPTYProcess(cmd *exec.Cmd, size *pty.Winsize, _ apitypes.BlockID) (*PTYProcess, error) {
	dimensions, err := consoleSize(size)
	if err != nil {
		return nil, err
	}
	inputReader, input, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer inputReader.Close()
	output, outputWriter, err := os.Pipe()
	if err != nil {
		input.Close()
		return nil, err
	}
	defer outputWriter.Close()
	var console windows.Handle
	if err := windows.CreatePseudoConsole(dimensions, windows.Handle(inputReader.Fd()), windows.Handle(outputWriter.Fd()), 0, &console); err != nil {
		input.Close()
		output.Close()
		return nil, err
	}
	process, err := startConsoleProcess(cmd, console)
	if err != nil {
		input.Close()
		output.Close()
		windows.ClosePseudoConsole(console)
		return nil, err
	}
	cmd.Process = process
	var mu sync.Mutex
	done := make(chan error, 1)
	var state *os.ProcessState
	go func() {
		state, err = process.Wait()
		_ = input.Close()
		mu.Lock()
		handle := console
		console = 0
		mu.Unlock()
		windows.ClosePseudoConsole(handle)
		done <- err
	}()
	return &PTYProcess{
		Reader: NewPTYReader(output), Input: input,
		Resize: func(size *pty.Winsize) error {
			dimensions, err := consoleSize(size)
			if err != nil {
				return err
			}
			mu.Lock()
			defer mu.Unlock()
			if console == 0 {
				return nil
			}
			return windows.ResizePseudoConsole(console, dimensions)
		},
		Wait: func() error {
			err := <-done
			cmd.ProcessState = state
			if err == nil && !state.Success() {
				return &exec.ExitError{ProcessState: state}
			}
			return err
		},
		Close: func() { _ = output.Close() },
	}, nil
}

func startConsoleProcess(cmd *exec.Cmd, console windows.Handle) (*os.Process, error) {
	app, err := windows.UTF16PtrFromString(cmd.Path)
	if err != nil {
		return nil, err
	}
	args, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(cmd.Args))
	if err != nil {
		return nil, err
	}
	dir, err := windows.UTF16PtrFromString(cmd.Dir)
	if err != nil {
		return nil, err
	}
	if cmd.Dir == "" {
		dir = nil
	}
	entries := cmd.Environ()
	for _, entry := range entries {
		if strings.ContainsRune(entry, 0) {
			return nil, errors.New("invalid NUL in process environment")
		}
	}
	env := utf16.Encode([]rune(strings.Join(entries, "\x00") + "\x00\x00"))
	attributes, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return nil, err
	}
	defer attributes.Delete()
	handle := *(*unsafe.Pointer)(unsafe.Pointer(&console))
	if err := attributes.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, handle, unsafe.Sizeof(console)); err != nil {
		return nil, err
	}
	start := windows.StartupInfoEx{ProcThreadAttributeList: attributes.List()}
	start.Cb = uint32(unsafe.Sizeof(start))
	start.Flags = windows.STARTF_USESTDHANDLES
	var info windows.ProcessInformation
	err = windows.CreateProcess(app, args, nil, nil, false, windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_UNICODE_ENVIRONMENT, &env[0], dir, &start.StartupInfo, &info)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(info.Process)
	defer windows.CloseHandle(info.Thread)
	process, err := os.FindProcess(int(info.ProcessId))
	if err != nil {
		_ = windows.TerminateProcess(info.Process, 1)
	}
	return process, err
}
