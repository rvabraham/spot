package session

import (
	"encoding/json"

	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type BlockCreateReq struct {
	Flavor string
	// ? Use the standard library's raw JSON representation in this module.
	Options json.RawMessage
	Label   apitypes.Label
}

func (req BlockCreateReq) Validate() error {
	if err := validateBlockFlavor(req.Flavor); err != nil {
		return err
	}
	_, err := normalizeLabel(req.Label)
	return err
}
