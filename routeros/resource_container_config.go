package routeros

import (
	"context"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// https://help.mikrotik.com/docs/display/ROS/Container#Container-Containerconfiguration
func ResourceContainerConfig() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/container/config"),
		MetaId:           PropId(Name),
		MetaSkipFields:   PropSkipFields("assumed_registry_url", "memory_current", "swap_current"),

		"registry_url": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "External registry url from where the container will be downloaded.",
		},
		"username": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Specifies the username for authentication (starting from ROS 7.8)",
		},
		"password": {
			Type:        schema.TypeString,
			Sensitive:   true,
			WriteOnly:   true,
			Optional:    true,
			Description: "Specifies the password for authentication (starting from ROS 7.8). This is a write-only attribute (not stored in plan or state); increment `password_wo_version` to update it.",
		},
		"password_wo_version": PropWriteOnlyVersion("password"),
		"ram_high": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "RAM usage limit.",
			DiffSuppressFunc: BytesEqual,
		},
		"memory_max": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Hard memory limit for each container, for example `512M`. A container that exceeds it is killed. If the container has its own limit, the lower one applies.",
			DiffSuppressFunc: containerBytesEqual,
		},
		"swap_max": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Swap limit for each container. If the container has its own limit, the lower one applies. The router needs swap space.",
			DiffSuppressFunc: containerBytesEqual,
		},
		"tmpdir": {
			Type:             schema.TypeString,
			Optional:         true,
			DiffSuppressFunc: pathEqual,
			Description:      "Container extraction directory.",
		},
		"layer_dir": {
			Type:             schema.TypeString,
			Optional:         true,
			DiffSuppressFunc: pathEqual,
			Description:      "Container layers directory.",
		},
	}

	write := func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		return SystemResourceCreateUpdate(ctx, resSchema, d, inputsClient{m.(Client), configuredLimits(d, "memory_max", "swap_max")})
	}

	return protectWifi7Inputs(&schema.Resource{
		CreateContext: write,
		ReadContext:   DefaultSystemRead(resSchema),
		UpdateContext: write,
		DeleteContext: DefaultSystemDelete(resSchema),

		Importer: &schema.ResourceImporter{
			StateContext: schema.ImportStatePassthroughContext,
		},

		Schema: resSchema,
	}, []string{"memory_max", "swap_max"})
}
