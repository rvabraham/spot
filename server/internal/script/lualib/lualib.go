package lualib

import (
	"math"
	"time"

	lua "github.com/yuin/gopher-lua"
)

// ? Numeric validation and saturation are recovered; diagnostic copy is provisional.
func CheckSeconds(state *lua.LState, group, name string, value lua.LValue) time.Duration {
	number, ok := value.(lua.LNumber)
	seconds := float64(number)
	if !ok || math.IsNaN(seconds) || seconds < 0 {
		state.RaiseError("%s.%s expects nonnegative seconds", group, name)
		return 0
	}
	nanos := seconds * float64(time.Second)
	if nanos >= float64(math.MaxInt64) {
		return time.Duration(math.MaxInt64)
	}
	return time.Duration(nanos)
}

func OptValue(state *lua.LState, index int) lua.LValue {
	if index > state.GetTop() {
		return lua.LNil
	}
	return state.Get(index)
}

// ? This subset replaces the concrete Lua interpreter with the error operation.
type ErrorRaiser interface {
	RaiseError(format string, args ...any)
}

// arm64: 0x100608340.
func RaiseContextError(state ErrorRaiser, err error) {
	state.RaiseError("%s", err.Error())
}
