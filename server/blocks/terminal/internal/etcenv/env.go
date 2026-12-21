package etcenv

import (
	"errors"
	"io"
	"os"
	"slices"
	"strings"
)

const maxSize = 1 << 20

func Fill(env []string, path string) ([]string, error) {
	defaults, err := Read(path)
	if err != nil {
		return env, err
	}
	return add(env, defaults), nil
}

func add(env, defaults []string) []string {
	present := make(map[string]bool, len(env))
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		present[key] = true
	}
	for _, entry := range defaults {
		key, _, _ := strings.Cut(entry, "=")
		if !present[key] && key != "GODEBUG" && key != "OSC7577_TOKEN" {
			env = append(env, entry)
		}
	}
	return env
}

func Read(path string) ([]string, error) {
	if path == "" {
		path = "/etc/environment"
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("environment file is not a regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxSize {
		i := strings.LastIndexByte(string(data[:maxSize]), '\n')
		data = data[:i+1]
	}
	return Parse(string(data)), nil
}

type parser struct {
	values []string
	index  map[string]int
}

func Parse(data string) []string {
	p := parser{index: make(map[string]int)}
	p.lines(data)
	return p.result()
}

func (p *parser) result() []string {
	return slices.DeleteFunc(p.values, func(entry string) bool { return entry == "" })
}

func (p *parser) lines(data string) {
	var logical strings.Builder
	for data != "" {
		line, rest, more := strings.Cut(data, "\n")
		data = rest
		line = strings.TrimSuffix(line, "\r")
		if more && !strings.ContainsRune(line, '#') && strings.HasSuffix(line, "\\") {
			logical.WriteString(strings.TrimSuffix(line, "\\"))
			continue
		}
		if logical.Len() != 0 {
			logical.WriteString(line)
			line = logical.String()
			logical.Reset()
		}
		p.line(line)
	}
}

func (p *parser) line(line string) {
	line = strings.TrimLeft(line, " \n\t")
	line = strings.TrimPrefix(line, "export ")
	if at := strings.IndexAny(line, "\n#"); at >= 0 {
		line = line[:at]
	}
	key, value, assignment := strings.Cut(line, "=")
	if key == "" {
		return
	}
	for i := range len(key) {
		c := key[i]
		if c != '_' && (c < '0' || c > '9') && (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') {
			return
		}
	}
	if !assignment {
		if i, found := p.index[key]; found {
			p.values[i] = ""
		}
		return
	}
	if len(value) != 0 && (value[0] == '"' || value[0] == '\'') {
		value = value[1:]
		if len(value) != 0 && (value[len(value)-1] == '"' || value[len(value)-1] == '\'') {
			value = value[:len(value)-1]
		}
	}
	entry := key + "=" + value
	if i, found := p.index[key]; found {
		p.values[i] = entry
	} else {
		p.index[key] = len(p.values)
		p.values = append(p.values, entry)
	}
}
