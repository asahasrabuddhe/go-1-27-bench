// Package sample is a nested module (its own go.mod, go 1.27) that
// demonstrates "go mod tidy" collapsing scattered require blocks. It is
// excluded from the parent module's build.
//
// Companion to https://ajitem.com/blog/go-1-27-net-http-testing-toolchain
package sample

import (
	"context"

	"golang.org/x/sync/errgroup"
	"golang.org/x/text/language"
)

// FetchAll runs one goroutine per tag, cancelling the rest on the first
// error. It is the shape a batch translation job takes: look up several
// locale tags concurrently and fail the whole batch if any lookup fails.
func FetchAll(ctx context.Context, rawTags []string) ([]language.Tag, error) {
	tags := make([]language.Tag, len(rawTags))
	g, ctx := errgroup.WithContext(ctx)
	for i, raw := range rawTags {
		i, raw := i, raw
		g.Go(func() error {
			// Check the group's context before doing any work: it is
			// cancelled either by the caller or by another goroutine in the
			// group returning an error, and an already-cancelled batch
			// should not still spend time parsing tags.
			if err := ctx.Err(); err != nil {
				return err
			}
			tag, err := language.Parse(raw)
			if err != nil {
				return err
			}
			tags[i] = tag
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	return tags, nil
}
