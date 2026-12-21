package terminal

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rvabraham/spot/server/blocks/terminal/internal/portscan"
)

// ? Use local ps and lsof on supported Unix hosts; do not inspect command arguments.
func ReadPorts(ctx context.Context, root int) PortsResp {
	return scanPorts(ctx, root, nil)
}

func scanPorts(ctx context.Context, root int, previous []PortOwner) PortsResp {
	if portscan.Supported() {
		return scanNativePorts(ctx, root, previous)
	}
	result := PortsResp{Status: "ok", Ports: []ListeningPort{}, Processes: []ProcessInfo{}}
	lsof, err := exec.LookPath("lsof")
	if err != nil {
		lsof, err = exec.LookPath("/usr/sbin/lsof")
		if err != nil {
			result.Status = "unsupported"
			return result
		}
	}
	table, err := ProcessTable(ctx)
	if err != nil {
		result.Status = "partial"
		return result
	}
	var pids []string
	var unreadable []int
	allowed := map[int]bool{}
	for pid := range table {
		for ancestor, depth := pid, 0; ancestor > 0 && depth <= len(table); ancestor, depth = table[ancestor].Parent, depth+1 {
			if ancestor != root {
				continue
			}
			pids = append(pids, strconv.Itoa(pid))
			allowed[pid] = true
			if table[pid].UID != os.Geteuid() && os.Geteuid() != 0 {
				unreadable = append(unreadable, pid)
			}
			break
		}
	}
	if len(pids) == 0 {
		return result
	}
	if !scanComplete(unreadable, root, func() bool { return childIsLogin(table[root]) }) {
		result.Status = "partial"
	}
	out, err := exec.CommandContext(ctx, lsof, "-nP", "-a", "-p", strings.Join(pids, ","), "-iTCP", "-sTCP:LISTEN", "-Fpfnt").Output()
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 || len(exit.Stderr) != 0 {
			result.Status = "partial"
		}
	}
	var pid int
	var family string
	now := time.Now()
	for _, line := range strings.Split(string(out), "\n") {
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case 'p':
			pid, _ = strconv.Atoi(line[1:])
		case 'f':
			family = ""
		case 't':
			family = line[1:]
		case 'n':
			address, number, err := net.SplitHostPort(line[1:])
			port, portErr := strconv.ParseUint(number, 10, 16)
			if !allowed[pid] || err != nil || portErr != nil {
				continue
			}
			if address == "*" {
				address = "0.0.0.0"
				if family == "IPv6" {
					address = "::"
				}
			}
			addr, err := netip.ParseAddr(address)
			if err != nil {
				continue
			}
			result.Ports = append(result.Ports, ListeningPort{
				Port: int(port), Address: addr.Unmap().String(), Protocol: "tcp", PID: pid,
				FirstSeen: now.UTC().Truncate(time.Second),
			})
		}
	}
	slices.SortFunc(result.Ports, func(a, b ListeningPort) int {
		if a.Port != b.Port {
			return a.Port - b.Port
		}
		if a.Address != b.Address {
			return strings.Compare(a.Address, b.Address)
		}
		return a.PID - b.PID
	})
	result.Ports = slices.CompactFunc(result.Ports, func(a, b ListeningPort) bool {
		return a.Port == b.Port && a.Address == b.Address
	})
	result.Processes = describePortOwners(ctx, result.Ports, table, previous)
	return result
}

func scanNativePorts(ctx context.Context, root int, previous []PortOwner) PortsResp {
	result := PortsResp{Status: "ok", Ports: []ListeningPort{}, Processes: []ProcessInfo{}}
	var scanner portscan.Scanner
	scan := scanner.Scan(ctx, []portscan.Target{{PID: root}})[0]
	if len(scan.Listeners) == 0 && len(scan.Unreadable) == 0 {
		if scan.Err != nil {
			result.Status = "partial"
		}
		return result
	}
	table, err := ProcessTable(ctx)
	if err != nil || scan.Err != nil || !scanComplete(scan.Unreadable, root, func() bool { return childIsLogin(table[root]) }) {
		result.Status = "partial"
	}
	now := time.Now().UTC().Truncate(time.Second)
	for _, listener := range scan.Listeners {
		result.Ports = append(result.Ports, ListeningPort{
			Port: int(listener.AddrPort.Port()), Address: listener.AddrPort.Addr().String(),
			Protocol: "tcp", PID: listener.PID, FirstSeen: now,
		})
	}
	result.Processes = describePortOwners(ctx, result.Ports, table, previous)
	return result
}

func scanComplete(unreadable []int, child int, isLogin func() bool) bool {
	return len(unreadable) == 0 || len(unreadable) == 1 && unreadable[0] == child && isLogin()
}

func childIsLogin(child ProcessEntry) bool {
	executable := child.Path
	if child.PID != 0 && runtime.GOOS == "linux" {
		executable, _ = os.Readlink(filepath.Join("/proc", strconv.Itoa(child.PID), "exe"))
	}
	return executable == "/usr/bin/login"
}

func describePortOwners(ctx context.Context, ports []ListeningPort, table map[int]ProcessEntry, previous []PortOwner) []PortOwner {
	cached := make(map[int]PortOwner, len(previous))
	for _, owner := range previous {
		cached[owner.PID] = owner
	}
	owners := SortedProcesses(ports, func(pid int) ProcessInfo {
		entry, ok := table[pid]
		if !ok {
			return ProcessInfo{}
		}
		if owner, ok := cached[pid]; ok && owner.Name == entry.Name && owner.UID == entry.UID {
			return owner
		}
		return entry.ProcessInfo.Describe(ctx)
	})
	return slices.DeleteFunc(owners, func(owner PortOwner) bool { return owner.PID == 0 })
}
