package localendpoint

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net"
	"path/filepath"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

func currentSID() (string, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	return user.User.Sid.String(), nil
}

func Default(runtimeDir string) (Endpoint, error) {
	sid, err := currentSID()
	if err != nil {
		return Endpoint{}, err
	}
	name := `\\.\pipe\spot-` + sid
	if runtimeDir != "" {
		dir, err := filepath.Abs(runtimeDir)
		if err != nil {
			return Endpoint{}, err
		}
		digest := sha256.Sum256([]byte(dir))
		name += fmt.Sprintf("-%x", digest[:4])
	}
	return Endpoint{"npipe", name}, nil
}

func dialPipe(ctx context.Context, path string) (net.Conn, error) {
	return winio.DialPipeAccessImpLevel(ctx, path, windows.GENERIC_READ|windows.GENERIC_WRITE, winio.PipeImpLevelIdentification)
}

func listenPipe(path string) (net.Listener, error) {
	sid, err := currentSID()
	if err != nil {
		return nil, err
	}
	return winio.ListenPipe(path, &winio.PipeConfig{SecurityDescriptor: "D:P(A;;GA;;;" + sid + ")"})
}

func PipePeer(conn net.Conn) (sid string, pid int, ok bool) {
	if conn.LocalAddr().Network() != "pipe" {
		return "", 0, false
	}
	if file, ok := conn.(interface{ Fd() uintptr }); ok {
		var peer uint32
		if err := windows.GetNamedPipeClientProcessId(windows.Handle(file.Fd()), &peer); err == nil {
			pid = int(peer)
		}
	}
	sid, err := currentSID()
	return sid, pid, err == nil
}
