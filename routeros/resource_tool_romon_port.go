package routeros

import (
	"context"
	"fmt"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

/*
Flags: * - DEFAULT
Columns: INTERFACE, FORBID, COST
#   INTERFACE  FORBID  COST
0 * all        no       100
*/

// romonPortAll is the interface of the built-in entry. The router always has this entry. It cannot be added, removed,
// enabled or disabled: "only cost, forbid and secrets can be changed for preset".
const romonPortAll = "all"

// https://manual.mikrotik.com/docs/cli-reference/tool/romon/port/
func ResourceToolRomonPort() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/tool/romon/port"),
		MetaId:           PropId(Id),

		KeyComment: PropCommentRw,
		"cost": {
			Type:             schema.TypeInt,
			Optional:         true,
			Description:      "Cost of the port.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyDefault:  PropDefaultRo,
		KeyDisabled: PropDisabledRw,
		KeyDynamic:  PropDynamicRo,
		"forbid": {
			Type:             schema.TypeBool,
			Optional:         true,
			Description:      "Whether the port is forbidden to take part in the RoMON network.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyInterface: {
			Type:     schema.TypeString,
			Required: true,
			Description: "Name of a physical port, or `all` for the built-in entry. RouterOS does not accept a bridge " +
				"or another master interface. A change from or to `all` replaces the resource.",
		},
		"secrets":            propRomonSecrets("Without them the port uses the secrets of `routeros_tool_romon`."),
		"secrets_wo_version": PropWriteOnlyVersion("secrets"),
	}

	builtinSchema := schemaWithSkipFields(resSchema, KeyComment, KeyDisabled, KeyInterface)
	writeBuiltin := func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		c := m.(Client)
		item, metadata := TerraformResourceDataToMikrotik(builtinSchema, d)

		rows, err := ReadItemsFiltered([]string{KeyInterface + "=" + romonPortAll}, metadata.Path, c)
		if err != nil {
			return diag.FromErr(err)
		}
		if len(*rows) != 1 {
			return diag.Errorf("expected one entry with interface=%s in %s, found %d", romonPortAll, metadata.Path, len(*rows))
		}
		id := (*rows)[0].GetID(Id)

		if len(item) != 0 {
			if _, err := UpdateItem(&ItemId{Id, id}, metadata.Path, item, c); err != nil {
				return diag.FromErr(err)
			}
		}
		d.SetId(id)

		return ResourceRead(ctx, resSchema, d, m)
	}

	return &schema.Resource{
		Description: "Manage the ports that take part in the RoMON network, in `/tool/romon/port`.\n\n" +
			"RouterOS always has a built-in entry with `interface = \"all\"`, which applies to every port without an " +
			"entry of its own. A resource with `interface = \"all\"` adopts this entry instead of adding one, and can " +
			"set only `cost`, `forbid` and `secrets`. Destroying that resource leaves the entry and its settings on " +
			"the router, so a `forbid = true` stays in force.",

		CreateContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			if d.Get(KeyInterface).(string) == romonPortAll {
				return writeBuiltin(ctx, d, m)
			}
			return ResourceCreate(ctx, resSchema, d, m)
		},
		ReadContext: DefaultRead(resSchema),
		UpdateContext: romonUpdate(func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			if d.Get(KeyInterface).(string) == romonPortAll {
				return writeBuiltin(ctx, d, m)
			}
			return ResourceUpdate(ctx, resSchema, d, m)
		}),
		DeleteContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			if d.Get(KeyInterface).(string) == romonPortAll {
				return SystemResourceDelete(ctx, resSchema, d, m)
			}
			return ResourceDelete(ctx, resSchema, d, m)
		},

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		CustomizeDiff: func(_ context.Context, d *schema.ResourceDiff, _ interface{}) error {
			before, after := d.GetChange(KeyInterface)
			if d.Id() != "" && before != after && (before == romonPortAll || after == romonPortAll) {
				if err := d.ForceNew(KeyInterface); err != nil {
					return err
				}
			}
			if after != romonPortAll {
				return nil
			}

			config := d.GetRawConfig()
			if v := rawConfigAttr(config, KeyDisabled); !v.IsNull() && v.IsKnown() && v.True() {
				return fmt.Errorf("RouterOS cannot disable the built-in entry with interface = %q: set forbid = true "+
					"to keep RoMON off every port without an entry of its own", romonPortAll)
			}
			if v := rawConfigAttr(config, KeyComment); !v.IsNull() && v.IsKnown() && v.AsString() != "" {
				return fmt.Errorf("RouterOS can change only cost, forbid and secrets of the built-in entry with "+
					"interface = %q: remove the comment", romonPortAll)
			}
			return nil
		},

		Schema: resSchema,
	}
}
