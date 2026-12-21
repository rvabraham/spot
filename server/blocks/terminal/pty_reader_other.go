//go:build !darwin && !freebsd && !linux

package terminal

import "os"

type PTYReader struct{ file *os.File }

func NewPTYReader(file *os.File) *PTYReader     { return &PTYReader{file} }
func (*PTYReader) Park()                        {}
func (r *PTYReader) Close()                     { _ = r.file.Close() }
func (r *PTYReader) File() *os.File             { return r.file }
func (r *PTYReader) Read(p []byte) (int, error) { return r.file.Read(p) }
