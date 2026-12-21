package http

import (
	"context"
	"net"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/rvabraham/spot/server/blocks/terminal"
)

func TestScanTerminalPorts(t *testing.T) {
	if _, err := exec.LookPath("lsof"); err != nil {
		t.Skip(err)
	}
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	result := terminal.ReadPorts(ctx, os.Getpid())
	for _, port := range result.Ports {
		if port.Port == listener.Addr().(*net.TCPAddr).Port && port.PID == os.Getpid() && port.Address == "127.0.0.1" && port.Protocol == "tcp" {
			return
		}
	}
	t.Fatalf("listener not reported: %+v", result)
}
