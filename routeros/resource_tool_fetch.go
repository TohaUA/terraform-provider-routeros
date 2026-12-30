package routeros

import (
	"context"
	"fmt"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// https://manual.mikrotik.com/docs/7.25/cli-reference/tool/fetch/
func ResourceToolFetch() *schema.Resource {
	// RouterOS 7.26 added tls-version. Observed on CHR over API and REST:
	// 7.25.3 refuses any fetch that carries it; 7.26rc4 completes the fetch
	// with each of the five choices and refuses an invalid one.
	r := newAPI725Action("/tool/fetch", api725Field{Wire: "tls-version", Kind: "enum",
		Enum: append(append([]string{}, tlsVersionsLegacy...), tlsVersions726...)})
	r.Schema["tls_version"].Description = "TLS protocol versions to allow for this fetch. " +
		"Requires RouterOS 7.26 or later; when omitted the router uses its default, `min-1.2`."
	require726 := require726CustomizeDiff("tls_version")
	r.CustomizeDiff = func(ctx context.Context, d *schema.ResourceDiff, m interface{}) error {
		if v, _ := d.Get("tls_version").(string); v != "" {
			if arguments, _ := d.Get("arguments").(map[string]interface{}); arguments != nil {
				if _, twice := arguments["tls-version"]; twice {
					return fmt.Errorf("tls-version is configured twice: remove it from arguments and keep tls_version")
				}
			}
		}
		return require726(ctx, d, m)
	}
	return r
}
