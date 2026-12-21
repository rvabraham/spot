//go:build darwin && cgo

package portscan

/*
#include <errno.h>
#include <libproc.h>
#include <net/if.h>
#include <netinet/in.h>
#include <string.h>
#include <sys/proc_info.h>
#include <sys/sysctl.h>

struct rex_listener {
	unsigned char bytes[16];
	unsigned short port;
	unsigned int scope;
	int v6;
};

static int rex_tcp_listener(int pid, int fd, struct rex_listener *out) {
	struct socket_fdinfo info;
	int n = proc_pidfdinfo(pid, fd, PROC_PIDFDSOCKETINFO, &info, sizeof info);
	if (n != sizeof info) return n <= 0 && (errno == EBADF || errno == ESRCH || errno == ENOENT) ? 0 : -1;
	if (info.psi.soi_kind != SOCKINFO_TCP || info.psi.soi_proto.pri_tcp.tcpsi_state != TSI_S_LISTEN) return 0;
	struct in_sockinfo *in = &info.psi.soi_proto.pri_tcp.tcpsi_ini;
	out->port = ntohs(in->insi_lport);
	if (!out->port) return 0;
	out->v6 = (in->insi_vflag & INI_IPV6) != 0;
	out->scope = 0;
	if (out->v6) {
		struct in6_addr addr = in->insi_laddr.ina_6;
		if (IN6_IS_ADDR_LINKLOCAL(&addr)) {
			out->scope = (addr.s6_addr[2] << 8) | addr.s6_addr[3];
			addr.s6_addr[2] = addr.s6_addr[3] = 0;
		}
		memcpy(out->bytes, &addr, 16);
	} else {
		memcpy(out->bytes, &in->insi_laddr.ina_46.i46a_addr4, 4);
	}
	return 1;
}
*/
import "C"

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"syscall"
	"unsafe"
)

func Supported() bool { return true }

type scanner struct {
	pids    []C.int
	fds     []C.struct_proc_fdinfo
	holders holders
	snap    snapshot
}

func (s *scanner) scan(ctx context.Context, targets []Target) []Result {
	out := make([]Result, len(targets))
	err := s.snap.read()
	for i, t := range targets {
		out[i].Err = t.validate()
		if out[i].Err == nil {
			out[i].Err = err
		}
		if out[i].Err != nil {
			continue
		}
		members := s.listMembers(t)
		s.holders.reset()
		for _, pid := range members {
			if err := ctx.Err(); err != nil {
				out[i].Err = err
				break
			}
			if !s.scanProcess(pid) {
				out[i].Unreadable = append(out[i].Unreadable, pid)
			}
		}
		out[i].Listeners = s.holders.appendTo(nil)
	}
	return out
}

func (s *scanner) listMembers(t Target) []int {
	members := s.snap.members(t)
	if t.TTY != 0 {
		if ttys, err := s.listPIDs(C.PROC_TTY_ONLY, t.TTY); err == nil {
			for _, pid := range ttys {
				if pid > 1 {
					members = append(members, int(pid))
				}
			}
		}
	}
	return sortCompact(members)
}

func (s *scanner) listPIDs(kind, id uint32) ([]C.int, error) {
	count, err := procListPIDs(kind, id, nil)
	if err != nil {
		return nil, err
	}
	for size := count + 32; size <= 1<<20; size *= 2 {
		if cap(s.pids) < size {
			s.pids = make([]C.int, size)
		}
		buf := s.pids[:size]
		n, err := procListPIDs(kind, id, buf)
		if err != nil {
			return nil, err
		}
		if n < size {
			return buf[:n], nil
		}
	}
	return nil, errors.New("process list exceeds scan limit")
}

func procListPIDs(kind, id uint32, pids []C.int) (int, error) {
	n, err := C.proc_listpids(C.uint32_t(kind), C.uint32_t(id), unsafe.Pointer(unsafe.SliceData(pids)), C.int(len(pids)*C.sizeof_int))
	if n <= 0 && err != nil {
		return 0, err
	}
	return int(n) / C.sizeof_int, nil
}

func (s *scanner) scanProcess(pid int) bool {
	fds, err := s.listFDs(pid)
	if err != nil {
		return errors.Is(err, syscall.ESRCH)
	}
	base := len(s.holders.list)
	start, err := s.startTime(pid)
	if err != nil {
		return errors.Is(err, syscall.ESRCH)
	}
	complete := true
	for _, fd := range fds {
		if fd.proc_fdtype != C.PROX_FDTYPE_SOCKET {
			continue
		}
		addr, status := listenerAddr(pid, int(fd.proc_fd))
		if status < 0 {
			complete = false
		} else if addr.IsValid() {
			s.holders.list = append(s.holders.list, holder{Listener{addr, pid}, start})
		}
	}
	if after, err := s.startTime(pid); err != nil || after != start {
		s.holders.list = s.holders.list[:base]
		return errors.Is(err, syscall.ESRCH)
	}
	return complete
}

func (s *scanner) listFDs(pid int) ([]C.struct_proc_fdinfo, error) {
	n, err := procPIDInfo(pid, C.PROC_PIDLISTFDS, nil, 0)
	if err != nil {
		return nil, err
	}
	for size := n/C.PROC_PIDLISTFD_SIZE + 32; size <= 1<<20; size *= 2 {
		if cap(s.fds) < size {
			s.fds = make([]C.struct_proc_fdinfo, size)
		}
		buf := s.fds[:size]
		n, err := procPIDInfo(pid, C.PROC_PIDLISTFDS, unsafe.Pointer(unsafe.SliceData(buf)), size*C.PROC_PIDLISTFD_SIZE)
		if err != nil {
			return nil, err
		}
		if n < size*C.PROC_PIDLISTFD_SIZE {
			return buf[:n/C.PROC_PIDLISTFD_SIZE], nil
		}
	}
	return nil, errors.New("descriptor list exceeds scan limit")
}

func procPIDInfo(pid, flavor int, p unsafe.Pointer, size int) (int, error) {
	n, err := C.proc_pidinfo(C.int(pid), C.int(flavor), 0, p, C.int(size))
	if n <= 0 && err != nil {
		return 0, err
	}
	return int(n), nil
}

func (*scanner) startTime(pid int) (uint64, error) {
	var info C.struct_proc_bsdinfo
	n, err := procPIDInfo(pid, C.PROC_PIDTBSDINFO, unsafe.Pointer(&info), C.PROC_PIDTBSDINFO_SIZE)
	if err != nil {
		return 0, err
	}
	if n != C.PROC_PIDTBSDINFO_SIZE {
		return 0, syscall.EIO
	}
	return uint64(info.pbi_start_tvsec)*1_000_000 + uint64(info.pbi_start_tvusec), nil
}

func listenerAddr(pid, fd int) (netip.AddrPort, int) {
	var listener C.struct_rex_listener
	status := int(C.rex_tcp_listener(C.int(pid), C.int(fd), &listener))
	if status != 1 {
		return netip.AddrPort{}, status
	}
	raw := *(*[16]byte)(unsafe.Pointer(&listener.bytes))
	addr := netip.AddrFrom4([4]byte(raw[:4]))
	if listener.v6 != 0 {
		addr = netip.AddrFrom16(raw).Unmap()
		if listener.scope != 0 && addr.Is6() {
			zone := strconv.Itoa(int(listener.scope))
			if iface, err := net.InterfaceByIndex(int(listener.scope)); err == nil {
				zone = iface.Name
			}
			addr = addr.WithZone(zone)
		}
	}
	return netip.AddrPortFrom(addr, uint16(listener.port)), status
}

type snapshot struct{ procs []C.struct_kinfo_proc }

func (s *snapshot) read() error {
	size, err := readProcesses(nil)
	if err != nil {
		return err
	}
	for n := size/C.sizeof_struct_kinfo_proc + 32; n <= 1<<20; n *= 2 {
		if cap(s.procs) < n {
			s.procs = make([]C.struct_kinfo_proc, n)
		}
		size, err := readProcesses(s.procs[:n])
		if errors.Is(err, syscall.ENOMEM) {
			continue
		}
		if err != nil {
			return err
		}
		s.procs = s.procs[:size/C.sizeof_struct_kinfo_proc]
		return nil
	}
	return errors.New("process snapshot exceeds scan limit")
}

func readProcesses(procs []C.struct_kinfo_proc) (int, error) {
	mib := [3]C.int{C.CTL_KERN, C.KERN_PROC, C.KERN_PROC_ALL}
	size := C.size_t(len(procs) * C.sizeof_struct_kinfo_proc)
	n, err := C.sysctl(&mib[0], C.uint(len(mib)), unsafe.Pointer(unsafe.SliceData(procs)), &size, nil, 0)
	if n != 0 {
		return 0, err
	}
	return int(size), nil
}

func (s *snapshot) members(t Target) []int {
	children := make(map[int][]int)
	for _, p := range s.procs {
		pid := int(p.kp_proc.p_pid)
		if pid != t.PID && pid > 1 {
			children[int(p.kp_eproc.e_ppid)] = append(children[int(p.kp_eproc.e_ppid)], pid)
		}
	}
	members := []int{t.PID}
	for i := 0; i < len(members); i++ {
		members = append(members, children[members[i]]...)
	}
	return members
}
