package cli

import (
	"errors"
	"fmt"
	"math"
)

// ? The fixture accepts a fractional percentage and returns fixture wire fields.
func parseSplitPlacement(direction string, percent float64) (axis, side string, ratio float64, err error) {
	if math.IsNaN(percent) || percent <= 0 || percent >= 100 {
		return "", "", 0, errors.New("--ratio must be greater than 0 and less than 100")
	}
	ratio = percent / 100
	switch direction {
	case "left":
		return "horizontal", "before", ratio, nil
	case "right":
		return "horizontal", "after", 1 - ratio, nil
	case "above":
		return "vertical", "before", ratio, nil
	case "below":
		return "vertical", "after", 1 - ratio, nil
	default:
		return "", "", 0, fmt.Errorf("invalid split direction %q (want right, left, above, or below)", direction)
	}
}
