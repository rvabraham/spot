package lualib

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	lua "github.com/yuin/gopher-lua"
)

type PluginDeclaration struct {
	Name     string
	Command  []string
	Env      []string
	Settings json.RawMessage
	Enabled  bool
	Source   string
}

type PluginDiagnostic struct {
	Name, Source, Message string
}

var pluginName = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9._-]*[a-z0-9])?$`)

func parsePlugin(value lua.LValue) (PluginDeclaration, error) {
	p := PluginDeclaration{Enabled: true}
	table, ok := value.(*lua.LTable)
	if !ok {
		return p, fmt.Errorf("expected a table, got %s", value.Type())
	}
	name, ok := table.RawGetString("name").(lua.LString)
	if !ok || name == "" {
		return p, fmt.Errorf("member %q is required", "name")
	}
	if !pluginName.MatchString(string(name)) {
		return p, fmt.Errorf("member %q: %q must use only lowercase letters, digits, '.', '-', and '_', and start and end with a letter or digit", "name", name)
	}
	p.Name = string(name)
	var err error
	table.ForEach(func(key, value lua.LValue) {
		if err != nil {
			return
		}
		switch key {
		case lua.LString("name"):
		case lua.LString("command"):
			p.Command, err = pluginCommand(value)
		case lua.LString("enabled"):
			if flag, ok := value.(lua.LBool); ok {
				p.Enabled = bool(flag)
			} else {
				err = fmt.Errorf("member %q must be a boolean, got %s", "enabled", value.Type())
			}
		case lua.LString("env"):
			p.Env, err = pluginEnv(value)
		case lua.LString("settings"):
			if _, ok := value.(*lua.LTable); !ok {
				err = fmt.Errorf("member %q must be a table, got %s", "settings", value.Type())
				return
			}
			var data any
			data, err = pluginJSON(value, 0)
			if err == nil {
				p.Settings, err = json.Marshal(data)
			}
		default:
			err = fmt.Errorf("unknown member %q, which this version of Rex does not know (the file may be meant for a different version of Rex)", key.String())
		}
	})
	if err == nil && len(p.Command) == 0 {
		err = fmt.Errorf("member %q is required", "command")
	}
	return p, err
}

func pluginCommand(value lua.LValue) ([]string, error) {
	table, ok := value.(*lua.LTable)
	if !ok {
		return nil, fmt.Errorf("member %q must be a list of strings, got %s", "command", value.Type())
	}
	var command []string
	var err error
	table.ForEach(func(key, value lua.LValue) {
		if err != nil {
			return
		}
		arg, ok := value.(lua.LString)
		if !ok || key != lua.LNumber(len(command)+1) || strings.ContainsRune(string(arg), 0) {
			err = fmt.Errorf("member %q must be a list of strings without NUL bytes", "command")
			return
		}
		command = append(command, string(arg))
	})
	if err != nil {
		return nil, err
	}
	if len(command) == 0 {
		return nil, fmt.Errorf("member %q is empty, but it needs at least the program", "command")
	}
	if !filepath.IsAbs(command[0]) {
		return nil, fmt.Errorf("member %q: the program %q must be an absolute path. Rex does not search PATH for a plugin's program", "command", command[0])
	}
	return command, nil
}

func pluginEnv(value lua.LValue) ([]string, error) {
	table, ok := value.(*lua.LTable)
	if !ok {
		return nil, fmt.Errorf("member %q must be a table of strings, got %s", "env", value.Type())
	}
	var env []string
	var err error
	table.ForEach(func(key, value lua.LValue) {
		if err != nil {
			return
		}
		name, ok := key.(lua.LString)
		if !ok || name == "" || strings.ContainsAny(string(name), "=\x00") {
			err = fmt.Errorf("member %q has an invalid variable name", "env")
		} else if val, ok := value.(lua.LString); ok && !strings.ContainsRune(string(val), 0) {
			env = append(env, string(name)+"="+string(val))
		} else {
			err = fmt.Errorf("member %q value of %q must be a string, got %s", "env", name, value.Type())
		}
	})
	slices.Sort(env)
	return env, err
}

func pluginJSON(value lua.LValue, depth int) (any, error) {
	switch v := value.(type) {
	case lua.LString:
		return string(v), nil
	case lua.LBool:
		return bool(v), nil
	case lua.LNumber:
		return float64(v), nil
	case *lua.LTable:
		if depth >= 32 {
			break
		}
		var array []any
		obj := make(map[string]any)
		var err error
		v.ForEach(func(key, item lua.LValue) {
			if err != nil {
				return
			}
			converted, itemErr := pluginJSON(item, depth+1)
			switch k := key.(type) {
			case lua.LString:
				obj[string(k)] = converted
			case lua.LNumber:
				if k == lua.LNumber(len(array)+1) {
					array = append(array, converted)
				} else {
					itemErr = fmt.Errorf("settings cannot contain a sparse list")
				}
			default:
				itemErr = fmt.Errorf("settings keys must be strings or list indices")
			}
			err = itemErr
		})
		if err != nil {
			return nil, err
		}
		if len(array) != 0 {
			if len(obj) != 0 {
				return nil, fmt.Errorf("settings cannot mix object keys and list indices")
			}
			return array, nil
		}
		return obj, nil
	}
	return nil, fmt.Errorf("settings must contain JSON-compatible values")
}
