package kittymedium

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func openFile(path string) (file, error) {
	if !isDrivePath(path) {
		return file{}, os.ErrPermission
	}
	name, err := windows.UTF16PtrFromString(`\\?\` + filepath.Clean(path))
	if err != nil {
		return file{}, err
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return file{}, err
	}
	var info windows.ByHandleFileInformation
	kind, err := windows.GetFileType(handle)
	if err == nil {
		err = windows.GetFileInformationByHandle(handle, &info)
	}
	if err != nil || kind != windows.FILE_TYPE_DISK || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		_ = windows.CloseHandle(handle)
		if err != nil {
			return file{}, err
		}
		return file{}, os.ErrPermission
	}
	return file{os.NewFile(uintptr(handle), path)}, nil
}

func (f file) canonicalPath() (string, error) {
	buf := make([]uint16, 260)
	for {
		n, err := windows.GetFinalPathNameByHandle(windows.Handle(f.Fd()), &buf[0], uint32(len(buf)), 0)
		if err != nil {
			return "", err
		}
		if n >= uint32(len(buf)) {
			buf = make([]uint16, n+1)
			continue
		}
		path := strings.TrimPrefix(windows.UTF16ToString(buf[:n]), `\\?\`)
		if !isDrivePath(path) {
			return "", os.ErrPermission
		}
		return path, nil
	}
}

func isDrivePath(path string) bool {
	volume := filepath.VolumeName(path)
	return len(volume) == 2 && volume[1] == ':' && !strings.ContainsRune(path[2:], ':')
}
