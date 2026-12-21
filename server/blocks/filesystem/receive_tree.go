package filesystem

import (
	"archive/tar"
	"context"
	"io"

	"github.com/rvabraham/spot/server/internal/treecopy"
)

func ReceiveTree(ctx context.Context, tr *tar.Reader, stream io.Reader, root *tar.Header, dst string, expected *DownloadTotals) error {
	return treecopy.Extract(ctx, tr, stream, root, dst, expected)
}
