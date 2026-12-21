package kittyapc

import (
	"bytes"
	"strconv"
	"strings"
)

const maxControl = 4097

type pair struct {
	key   byte
	value string
}

type Control struct {
	fields []pair
}

func (c Control) Value(key byte) string { return c.value(key) }

func (c Control) Number(key byte) int64 {
	n, _ := parseInt(c.value(key), false)
	return n
}

type scanner struct {
	rest string
	done bool
}

func (s *scanner) next() (pair, bool) {
	if s.done {
		return pair{}, false
	}
	field, rest, more := strings.Cut(s.rest, ",")
	s.rest, s.done = rest, !more
	return s.finish(field)
}

func (s *scanner) finish(field string) (pair, bool) {
	if len(field) < 3 || field[1] != '=' || !letter(field[0]) {
		return pair{}, false
	}
	return finishValue(field[0], field[2:])
}

func finishValue(key byte, value string) (pair, bool) {
	if len(value) == 1 && letter(value[0]) {
		return pair{key, value}, true
	}
	_, ok := parseInt(value, strings.ContainsRune("HVz", rune(key)))
	return pair{key, value}, ok
}

func letter(b byte) bool { return 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z' }

func parseInt(value string, signed bool) (int64, bool) {
	digits := strings.TrimPrefix(strings.TrimPrefix(value, "+"), "-")
	if digits == "" || digits[0] == '_' || digits[len(digits)-1] == '_' {
		return 0, false
	}
	value = strings.ReplaceAll(value, "_", "")
	if signed {
		n, err := strconv.ParseInt(value, 10, 32)
		return n, err == nil
	}
	n, err := strconv.ParseUint(strings.TrimPrefix(value, "+"), 10, 32)
	return int64(n), err == nil
}

func parseControl(src []byte, complete bool) (Control, bool) {
	if len(src) > maxControl || !complete {
		return Control{}, false
	}
	c := Control{}
	if len(src) == 0 {
		return c, true
	}
	s := scanner{rest: string(src)}
	for !s.done {
		f, ok := s.next()
		if !ok {
			return Control{}, false
		}
		c.fields = append(c.fields, f)
	}
	return c, true
}

func (c Control) value(key byte) string {
	for i := len(c.fields) - 1; i >= 0; i-- {
		if c.fields[i].key == key {
			return c.fields[i].value
		}
	}
	return ""
}

func (c *Control) byteValue(key, fallback byte) byte {
	v := c.value(key)
	if v == "" {
		return fallback
	}
	if len(v) == 1 && letter(v[0]) {
		return v[0]
	}
	n, ok := parseInt(v, false)
	if ok && n < 256 {
		return byte(n)
	}
	return 0
}

func (c *Control) transmission() (byte, bool) {
	switch c.byteValue('a', 't') {
	case 't', 'T', 'q', 'f':
	default:
		return 0, false
	}
	m := c.byteValue('t', 'd')
	return m, (m == 'd' || m == 'f' || m == 't' || m == 's') && (c.value('o') == "" || c.value('o') == "z")
}

type Decision uint8

const (
	NeedMore Decision = iota
	Pass
	Hold
)

func prefix(p []byte) (int, Decision) {
	if len(p) == 0 || len(p) == 1 && p[0] == '\x1b' {
		return 0, NeedMore
	}
	if p[0] == 0x9f {
		return 1, Hold
	}
	if bytes.HasPrefix(p, []byte("\x1b_")) {
		return 2, Hold
	}
	return 0, Pass
}

func Decide(p []byte) Decision {
	n, d := prefix(p)
	if d != Hold {
		return d
	}
	p = p[n:]
	if len(p) == 0 {
		return NeedMore
	}
	if p[0] != 'G' {
		return Pass
	}
	control, _, done := bytes.Cut(p[1:], []byte(";"))
	if len(control) > maxControl {
		return Pass
	}
	if !done {
		return NeedMore
	}
	c, ok := parseControl(control, true)
	if m, valid := c.transmission(); ok && valid && m != 'd' {
		return Hold
	}
	return Pass
}

type Transmission struct {
	Control Control
	Medium  byte
	Payload []byte
}

func Inspect(p []byte) (Transmission, bool) {
	n, d := prefix(p)
	if d != Hold {
		return Transmission{}, false
	}
	p = p[n:]
	switch {
	case bytes.HasSuffix(p, []byte("\x1b\\")):
		p = p[:len(p)-2]
	case bytes.HasSuffix(p, []byte{0x9c}):
		p = p[:len(p)-1]
	default:
		return Transmission{}, false
	}
	if len(p) == 0 || p[0] != 'G' {
		return Transmission{}, false
	}
	fields, data, present := bytes.Cut(p[1:], []byte(";"))
	c, ok := parseControl(fields, present)
	m, transfer := c.transmission()
	return Transmission{c, m, data}, ok && transfer
}

func (t *Transmission) Compressible() bool {
	return t.Control.value('o') == "" && t.Control.value('f') != "100"
}

func (t *Transmission) SuppressesErrors() bool {
	n, _ := parseInt(t.Control.value('q'), false)
	return n > 1
}

func (c *Control) appendDirect(dst []byte, query, compressed bool) []byte {
	for _, f := range c.fields {
		switch f.key {
		case 't', 'O', 'S', 'o', 'q', 'm':
			continue
		case 'a':
			if query {
				continue
			}
		}
		dst = append(dst, f.key, '=')
		dst = append(dst, f.value...)
		dst = append(dst, ',')
	}
	if query {
		dst = append(dst, "a=q,"...)
	}
	if compressed {
		dst = append(dst, "o=z,"...)
	}
	return append(dst, "t=d"...)
}

func (t *Transmission) appendDirect(dst, payload []byte, query, compressed bool) []byte {
	dst = append(dst, "\x1b_G"...)
	dst = t.Control.appendDirect(dst, query, compressed)
	dst = append(dst, ';')
	dst = append(dst, payload...)
	return append(dst, "\x1b\\"...)
}

func (t *Transmission) AppendDirect(dst, payload []byte, compressed bool) []byte {
	return t.appendDirect(dst, payload, false, compressed)
}

func (t *Transmission) AppendDirectQuery(dst, payload []byte, compressed bool) []byte {
	return t.appendDirect(dst, payload, true, compressed)
}

func (t *Transmission) AppendQuiet(dst []byte) []byte {
	dst = append(dst, "\x1b_G"...)
	for _, f := range t.Control.fields {
		if f.key != 'q' {
			dst = append(dst, f.key, '=')
			dst = append(dst, f.value...)
			dst = append(dst, ',')
		}
	}
	dst = append(dst, "q=2;"...)
	dst = append(dst, t.Payload...)
	return append(dst, "\x1b\\"...)
}

func (t *Transmission) AppendErrorResponse(dst []byte, message string) []byte {
	if t.SuppressesErrors() {
		return dst
	}
	i, image := t.Control.value('i'), t.Control.value('I')
	if i == "" && image == "" {
		return dst
	}
	dst = append(dst, "\x1b_G"...)
	if i != "" {
		dst = append(dst, "i="...)
		dst = append(dst, i...)
	}
	if image != "" {
		if i != "" {
			dst = append(dst, ',')
		}
		dst = append(dst, "I="...)
		dst = append(dst, image...)
	}
	dst = append(dst, ';')
	dst = append(dst, message...)
	return append(dst, "\x1b\\"...)
}
