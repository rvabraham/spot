package kittymedium

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/rvabraham/spot/server/blocks/terminal/internal/kittyapc"
)

var errInvalid = errors.New("invalid image data")

type readLimitError struct{ error }

func (e readLimitError) Error() string { return e.error.Error() }

func (e *readLimitError) Unwrap() error { return e.error }

type Options struct {
	TempDir  string
	MaxBytes int64
}

func DefaultOptions() Options { return Options{os.TempDir(), 128 << 20} }

func ErrorMessage(err error) string {
	var limit *readLimitError
	switch {
	case errors.As(err, &limit):
		return "EFBIG: image too large"
	case errors.Is(err, os.ErrPermission):
		return "EACCES: permission denied"
	case errors.Is(err, syscall.ENOSYS):
		return "ENOSYS: unsupported medium"
	default:
		return "EINVAL: invalid data"
	}
}

func bytesPerPixel(format int64) (int64, bool) {
	switch format {
	case 0, 32:
		return 4, true
	case 24:
		return 3, true
	case 100:
		return 0, true
	default:
		return 0, false
	}
}

func checkCommand(t kittyapc.Transmission) error {
	c := t.Control
	if c.Number('i') != 0 && c.Number('I') != 0 ||
		c.Value('a') == "q" && c.Number('i') == 0 ||
		c.Value('a') == "f" && c.Number('i') == 0 && c.Number('I') == 0 {
		return errInvalid
	}
	if _, ok := bytesPerPixel(c.Number('f')); !ok {
		return errInvalid
	}
	return nil
}

func checkRawSize(c kittyapc.Control, n int64, max int64) error {
	bpp, _ := bytesPerPixel(c.Number('f'))
	if bpp == 0 {
		return nil
	}
	w, h := c.Number('s'), c.Number('v')
	if w < 1 || h < 1 || w > 10000 || h > 10000 {
		return errInvalid
	}
	if w*h*bpp > max {
		return &readLimitError{errInvalid}
	}
	if c.Value('o') == "" && w*h*bpp != n {
		return errInvalid
	}
	return nil
}

func decodePayload(payload []byte) (string, error) {
	if len(payload) > 8192 {
		return "", errInvalid
	}
	s, err := base64.StdEncoding.DecodeString(string(payload))
	if err != nil || len(s) == 0 || bytes.IndexByte(s, 0) >= 0 {
		return "", errInvalid
	}
	return string(s), nil
}

func AppendImage(dst []byte, tx kittyapc.Transmission, opts Options) ([]byte, error) {
	if opts.MaxBytes <= 0 {
		opts = DefaultOptions()
	}
	if err := checkCommand(tx); err != nil {
		return dst, err
	}
	name, err := decodePayload(tx.Payload)
	if err != nil {
		return dst, err
	}
	var data []byte
	switch tx.Medium {
	case 'f', 't':
		data, err = readFile(name, tx, opts)
	case 's':
		data, err = readSharedMemory(name, tx, opts)
	default:
		err = errInvalid
	}
	if err != nil {
		return dst, err
	}
	return append(dst, data...), nil
}

type file struct{ *os.File }

func openFile(path string) (file, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return file{}, err
	}
	return file{os.NewFile(uintptr(fd), path)}, nil
}

func (f file) close() error                                 { return f.Close() }
func (f file) stat() (os.FileInfo, error)                   { return f.Stat() }
func (f file) readAt(dst []byte, offset int64) (int, error) { return f.ReadAt(dst, offset) }

func checkCanonicalPath(p string) error {
	if !filepath.IsAbs(p) || filepath.Clean(p) != p {
		return errInvalid
	}
	for _, root := range []string{"/proc", "/sys", "/dev"} {
		if p == root || strings.HasPrefix(p, root+"/") && !strings.HasPrefix(p, "/dev/shm/") {
			return os.ErrPermission
		}
	}
	return nil
}

func inTempDir(path, dir string) bool {
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, "../")
}

func sharedMemoryRange(c kittyapc.Control, total, max int64) (int64, int64, error) {
	offset, count := c.Number('O'), c.Number('S')
	if offset < 0 || offset >= total || count < 0 || count > total-offset {
		return 0, 0, errInvalid
	}
	if count == 0 {
		count = total - offset
	}
	if count > max {
		return 0, 0, &readLimitError{errInvalid}
	}
	return offset, count, nil
}

func checkPNGHeader(data []byte) error {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 10000 || cfg.Height > 10000 {
		return errInvalid
	}
	return nil
}

func pngLen(data []byte) (int, error) {
	if len(data) < 8 {
		return 0, errInvalid
	}
	for p := 8; len(data)-p >= 12; {
		n := uint64(binary.BigEndian.Uint32(data[p:]))
		if n > uint64(len(data)-p-12) {
			break
		}
		end := p + 12 + int(n)
		if string(data[p+4:p+8]) == "IEND" && n == 0 {
			return end, nil
		}
		p = end
	}
	return 0, errInvalid
}

func checkFileHeader(t kittyapc.Transmission, data []byte, max int64) ([]byte, error) {
	if t.Control.Number('f') == 100 && t.Control.Value('o') == "" {
		if err := checkPNGHeader(data); err != nil {
			return nil, err
		}
		n, err := pngLen(data)
		if err != nil {
			return nil, err
		}
		return data[:n], nil
	}
	return data, checkRawSize(t.Control, int64(len(data)), max)
}

func readFile(path string, t kittyapc.Transmission, opt Options) ([]byte, error) {
	if !filepath.IsAbs(path) {
		return nil, errInvalid
	}
	f, err := openFile(path)
	if err != nil {
		return nil, err
	}
	defer f.close()
	canonical, err := f.canonicalPath()
	if err != nil {
		return nil, err
	}
	if err := checkCanonicalPath(canonical); err != nil {
		return nil, err
	}
	temp := t.Medium == 't'
	if temp && (!inTempDir(canonical, opt.TempDir) || !strings.Contains(filepath.Base(canonical), "tty-graphics-protocol")) {
		return nil, os.ErrPermission
	}
	info, err := f.stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errInvalid
	}
	offset, count, err := sharedMemoryRange(t.Control, info.Size(), opt.MaxBytes)
	if err != nil {
		return nil, err
	}
	data := make([]byte, count)
	if n, err := f.readAt(data, offset); err != nil || int64(n) != count {
		return nil, errors.Join(io.ErrUnexpectedEOF, err)
	}
	data, err = checkFileHeader(t, data, opt.MaxBytes)
	if err == nil && temp {
		if current, e := os.Lstat(canonical); e == nil && os.SameFile(info, current) {
			err = os.Remove(canonical)
		}
	}
	return data, err
}

func validSharedMemoryName(name string) bool {
	return len(name) > 1 && len(name) <= 31 && name[0] == '/' &&
		!strings.ContainsAny(name[1:], "/\x00") && name != "/." && name != "/.."
}
