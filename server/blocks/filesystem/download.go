package filesystem

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/rvabraham/spot/server/internal/treecopy"
)

type DownloadTotals = treecopy.Totals

func (b *Block) DownloadPaths(ctx context.Context, cwd string, paths []string, recursive bool, ttl time.Duration) (string, DownloadTotals, error) {
	plan, totals, err := planDownload(ctx, cwd, paths, recursive)
	if err != nil {
		return "", DownloadTotals{}, err
	}
	id, err := b.reserveTransfer(transfer{plan: plan}, ttl)
	if err != nil {
		return "", DownloadTotals{}, err
	}
	return id, totals, nil
}

// ? Native treecopy limits and collision diagnostics are not yet mapped.
func planDownload(ctx context.Context, cwd string, paths []string, recursive bool) (*treecopy.Plan, DownloadTotals, error) {
	if len(paths) == 0 {
		return nil, DownloadTotals{}, errors.New("download paths required")
	}
	plan := new(treecopy.Plan)
	roots := make(map[string]bool)
	for _, input := range paths {
		if err := ctx.Err(); err != nil {
			return nil, DownloadTotals{}, err
		}
		resolved, err := resolvePath(input, cwd)
		if err != nil {
			return nil, DownloadTotals{}, err
		}
		matches, err := expand(resolved)
		if err != nil {
			return nil, DownloadTotals{}, err
		}
		for _, root := range matches {
			name := filepath.Base(root)
			if !filepath.IsLocal(name) || name == "." || roots[name] {
				return nil, DownloadTotals{}, fmt.Errorf("invalid or duplicate download root %q", name)
			}
			roots[name] = true
			if err := plan.Add(ctx, root, name, recursive); err != nil {
				return nil, DownloadTotals{}, err
			}
		}
	}
	return plan, plan.Totals(), nil
}

func PlanUploadTree(ctx context.Context, source string) (DownloadTotals, func(context.Context, io.Writer) error, error) {
	root, err := filepath.EvalSymlinks(source)
	if err != nil {
		return DownloadTotals{}, nil, err
	}
	plan, err := treecopy.NewPlan(ctx, root, filepath.Base(source), true)
	if err != nil {
		return DownloadTotals{}, nil, err
	}
	return plan.Totals(), func(ctx context.Context, dst io.Writer) error { return treecopy.Pack(ctx, plan, dst) }, nil
}
