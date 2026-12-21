//go:build darwin && cgo

package terminal

/*
#include <errno.h>
#include <libproc.h>
#include <stdbool.h>
#include <sys/proc_info.h>
#include <sys/sysctl.h>
#include <unistd.h>

static bool process_in_exec(int pid) {
	struct proc_bsdinfo before, after;
	if (proc_pidinfo(pid, PROC_PIDTBSDINFO, 0, &before, sizeof before) != sizeof before ||
	    before.pbi_uid != getuid()) {
		return false;
	}
	int mib[] = { CTL_KERN, KERN_PROCARGS2, pid };
	size_t size = 0;
	if (sysctl(mib, 3, NULL, &size, NULL, 0) == 0 || errno != ENOEXEC) {
		return false;
	}
	return proc_pidinfo(pid, PROC_PIDTBSDINFO, 0, &after, sizeof after) == sizeof after &&
	       after.pbi_uid == getuid() &&
	       before.pbi_start_tvsec == after.pbi_start_tvsec &&
	       before.pbi_start_tvusec == after.pbi_start_tvusec;
}
*/
import "C"

import (
	"bytes"
	"encoding/binary"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"unsafe"
)

func darwinProcessArgs(pid int) []string {
	mib := [...]C.int{C.CTL_KERN, C.KERN_PROCARGS2, C.int(pid)}
	var size C.size_t
	if C.sysctl(&mib[0], 3, nil, &size, nil, 0) != 0 || size < 4 || size > 1<<20 {
		return nil
	}
	data := make([]byte, int(size))
	if C.sysctl(&mib[0], 3, unsafe.Pointer(&data[0]), &size, nil, 0) != 0 || size < 4 {
		return nil
	}
	count := int(binary.NativeEndian.Uint32(data[:4]))
	_, data, ok := bytes.Cut(data[4:size], []byte{0})
	if !ok || count <= 0 || count > len(data) {
		return nil
	}
	data = bytes.TrimLeft(data, "\x00")
	return splitProcessArgs(data, count)
}

func darwinProcessStart(pid int) string {
	var info C.struct_proc_bsdinfo
	if C.proc_pidinfo(C.int(pid), C.PROC_PIDTBSDINFO, 0, unsafe.Pointer(&info), C.sizeof_struct_proc_bsdinfo) != C.sizeof_struct_proc_bsdinfo ||
		info.pbi_uid != C.getuid() || info.pbi_start_tvsec == 0 {
		return ""
	}
	return strconv.FormatUint(uint64(info.pbi_start_tvsec), 10) + "." + strconv.FormatUint(uint64(info.pbi_start_tvusec), 10)
}

func processExecutable(pid int) string {
	var buffer [C.PROC_PIDPATHINFO_MAXSIZE]byte
	if C.proc_pidpath(C.int(pid), unsafe.Pointer(&buffer[0]), C.uint32_t(len(buffer))) <= 0 {
		return ""
	}
	path, _, _ := strings.Cut(string(buffer[:]), "\x00")
	return path
}

func processInExec(pid int) bool {
	return pid > 0 && bool(C.process_in_exec(C.int(pid)))
}

func processShortStat(pid int) (int, string, bool) {
	var info C.struct_proc_bsdshortinfo
	if C.proc_pidinfo(C.int(pid), C.PROC_PIDT_SHORTBSDINFO, 0, unsafe.Pointer(&info), C.PROC_PIDT_SHORTBSDINFO_SIZE) != C.PROC_PIDT_SHORTBSDINFO_SIZE {
		return 0, "", false
	}
	name, _, _ := strings.Cut(C.GoStringN(&info.pbsi_comm[0], C.int(len(info.pbsi_comm))), "\x00")
	return int(info.pbsi_ppid), name, true
}

func darwinProcessCwd(pid int) (string, bool) {
	var info C.struct_proc_vnodepathinfo
	if C.proc_pidinfo(C.int(pid), C.PROC_PIDVNODEPATHINFO, 0, unsafe.Pointer(&info), C.sizeof_struct_proc_vnodepathinfo) != C.sizeof_struct_proc_vnodepathinfo {
		return "", true
	}
	return C.GoString(&info.pvi_cdir.vip_path[0]), true
}

func darwinProcessGroupLeader(pid int) (ProcessInfo, bool) {
	var info C.struct_proc_bsdinfo
	if C.proc_pidinfo(C.int(pid), C.PROC_PIDTBSDINFO, 0, unsafe.Pointer(&info), C.sizeof_struct_proc_bsdinfo) != C.sizeof_struct_proc_bsdinfo ||
		int(info.pbi_pgid) != pid {
		return ProcessInfo{}, false
	}
	path := processExecutable(pid)
	if path == "" {
		return ProcessInfo{}, false
	}
	uid := int(info.pbi_uid)
	name := strconv.Itoa(uid)
	if account, err := user.LookupId(name); err == nil {
		name = account.Username
	}
	return ProcessInfo{PID: pid, UID: uid, User: name, Path: path, Name: filepath.Base(path)}, true
}
