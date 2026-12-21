package terminal

import (
	"context"

	"github.com/rvabraham/spot/server/blocks/terminal/internal/dirlist"
)

type ListDirReq = dirlist.Request
type ListDirResp = dirlist.Response

func ListDir(ctx context.Context, path, home string, req ListDirReq) (ListDirResp, error) {
	return dirlist.List(ctx, path, home, req, MaxCaptureBytes)
}

func ResolvePath(name, cwd, home string) string {
	return dirlist.Resolve(name, cwd, home)
}
