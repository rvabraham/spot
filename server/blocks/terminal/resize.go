package terminal

import (
	"fmt"
	"slices"
	"time"
)

type DesiredSize struct {
	Client        string    `json:"client_id"`
	Columns       int       `json:"columns"`
	Rows          int       `json:"rows"`
	Updated       time.Time `json:"updated_at"`
	Width, Height *uint32   `json:"-"`
}

type DesiredSizes []DesiredSize

func (d *DesiredSizes) Request(client, owner string, r ResizeReq) bool {
	if at := slices.IndexFunc(*d, func(size DesiredSize) bool { return size.Client == client }); at >= 0 {
		*d = slices.Delete(*d, at, at+1)
	}
	*d = slices.Insert(*d, 0, DesiredSize{client, int(r.Columns), int(r.Rows), time.Now().UTC(), r.Width, r.Height})
	return owner == "" || owner == client
}

func (d DesiredSizes) ForOwner(owner string) (DesiredSize, bool) {
	for _, size := range d {
		if owner == "" || size.Client == owner {
			return size, true
		}
	}
	return DesiredSize{}, false
}

func (d DesiredSizes) Reply(columns, rows, width, height int, owner *string) map[string]any {
	return map[string]any{"columns": columns, "rows": rows, "cell_width_px": width,
		"cell_height_px": height, "owner": owner, "desired": append([]DesiredSize{}, d...)}
}

func SizeChanged(columns, rows, width, height int) map[string]int {
	return map[string]int{"columns": columns, "rows": rows, "cell_width_px": width, "cell_height_px": height}
}

type ResizeReq struct {
	Columns uint32  `json:"columns"`
	Rows    uint32  `json:"rows"`
	Width   *uint32 `json:"cell_width_px"`
	Height  *uint32 `json:"cell_height_px"`
}

func (r ResizeReq) Validate() error {
	const limit = 65535
	switch {
	case r.Columns == 0 || r.Columns > limit:
		return fmt.Errorf("columns must be between 1 and %d", limit)
	case r.Rows == 0 || r.Rows > limit:
		return fmt.Errorf("rows must be between 1 and %d", limit)
	case (r.Width == nil) != (r.Height == nil):
		return fmt.Errorf("cell_width_px and cell_height_px must be provided together")
	case r.Width == nil:
		return nil
	case *r.Width == 0 || *r.Height == 0:
		return fmt.Errorf("cell pixel metrics must be nonzero")
	case *r.Width > limit || *r.Height > limit:
		return fmt.Errorf("cell pixel metrics must be at most %d", limit)
	}
	return nil
}

func (r ResizeReq) CellSize(width, height int) (int, int) {
	if r.Width != nil && r.Height != nil {
		return int(*r.Width), int(*r.Height)
	}
	return width, height
}
