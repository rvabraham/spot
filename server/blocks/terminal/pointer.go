package terminal

import (
	"fmt"
	"math"
	"strings"
)

type Pixel struct {
	X int `json:"x"`
	Y int `json:"y"`
}

type Pointer struct {
	X     int    `json:"x"`
	Y     int    `json:"y"`
	Pixel *Pixel `json:"pixel"`
	Mods  string `json:"mods"`
}

func (p Pointer) SurfacePosition(width, height int) Pixel {
	if p.Pixel != nil {
		return *p.Pixel
	}
	return Pixel{p.X*width + width/2, p.Y*height + height/2}
}

func (p Pointer) Modifiers() uint16 {
	var mods uint16
	for _, mod := range strings.Split(p.Mods, "+") {
		switch mod {
		case "shift":
			mods |= 1
		case "ctrl":
			mods |= 2
		case "alt":
			mods |= 4
		case "super":
			mods |= 8
		}
	}
	return mods
}

type MouseEvent struct {
	Pointer
	Button  string          `json:"button"`
	Buttons map[string]bool `json:"buttons"`
	Action  string          `json:"action"`
}

func MouseButton(name string) int {
	switch name {
	case "left":
		return 1
	case "right":
		return 2
	case "middle":
		return 3
	case "wheel_up":
		return 4
	case "wheel_down":
		return 5
	case "wheel_left":
		return 6
	case "wheel_right":
		return 7
	}
	return 0
}

func (e MouseEvent) Validate() error {
	switch e.Action {
	case "press", "release":
		if MouseButton(e.Button) == 0 {
			return fmt.Errorf("bad_request: invalid mouse button")
		}
	case "motion":
	default:
		return fmt.Errorf("bad_request: invalid mouse action")
	}
	return nil
}

type WheelEvent struct {
	Pointer
	DeltaX    float64 `json:"delta_x"`
	DeltaY    float64 `json:"delta_y"`
	DeltaZ    float64 `json:"delta_z"`
	DeltaMode string  `json:"delta_mode"`
}

func (e WheelEvent) Validate() error {
	switch e.DeltaMode {
	case "pixel", "line", "page":
		return nil
	}
	return fmt.Errorf("bad_request: invalid wheel delta mode")
}

func (e WheelEvent) ViewportDelta(height, rows int) int {
	delta := e.DeltaY
	switch e.DeltaMode {
	case "pixel":
		if height == 0 {
			return 0
		}
		delta /= float64(height)
	case "page":
		delta *= float64(max(rows, 1))
	}
	return int(max(-1<<30, min(1<<30, delta)))
}

func (e WheelEvent) MouseEvent() (MouseEvent, bool) {
	switch {
	case math.Abs(e.DeltaY) >= math.Abs(e.DeltaX) && e.DeltaY < 0:
		return MouseEvent{Pointer: e.Pointer, Button: "wheel_up", Action: "press"}, true
	case math.Abs(e.DeltaY) >= math.Abs(e.DeltaX) && e.DeltaY > 0:
		return MouseEvent{Pointer: e.Pointer, Button: "wheel_down", Action: "press"}, true
	case e.DeltaX < 0:
		return MouseEvent{Pointer: e.Pointer, Button: "wheel_left", Action: "press"}, true
	case e.DeltaX > 0:
		return MouseEvent{Pointer: e.Pointer, Button: "wheel_right", Action: "press"}, true
	}
	return MouseEvent{}, false
}
