// Package customdiff combines functions for schema.Resource.CustomizeDiff.
package customdiff

import (
	"context"
	"errors"
	"log"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// ComputedIf makes the planned value of key unknown when f returns true.
func ComputedIf(key string, f func(ctx context.Context, d *schema.ResourceDiff, meta any) bool) schema.CustomizeDiffFunc {
	return func(ctx context.Context, d *schema.ResourceDiff, meta any) error {
		if f(ctx, d, meta) {
			if err := d.SetNewComputed(key); err != nil {
				log.Printf("[WARN] cannot make %q unknown: %v", key, err)
			}
		}
		return nil
	}
}

// All runs every function and returns all their errors.
func All(funcs ...schema.CustomizeDiffFunc) schema.CustomizeDiffFunc {
	return func(ctx context.Context, d *schema.ResourceDiff, meta any) error {
		var errs []error
		for _, f := range funcs {
			errs = append(errs, f(ctx, d, meta))
		}
		return errors.Join(errs...)
	}
}
