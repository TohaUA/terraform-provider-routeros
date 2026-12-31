package routeros

import (
	"context"
	"fmt"
	"net"
	"strings"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

// ResourceInterfaceBridgeHost manages the static entries of /interface/bridge/host.
// https://manual.mikrotik.com/docs/cli-reference/interface/bridge/host/
//
// The same table holds the hosts the bridge learned. They have the dynamic flag, and this resource never manages them. The
// external flag does not tell them apart: older versions of the manual say that a static entry on a hardware-offloaded port
// has it too.
func ResourceInterfaceBridgeHost() *schema.Resource {
	const path = "/interface/bridge/host"

	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath(path),
		MetaId:           PropId(Id),
		MetaSkipFields: PropSkipFields("about", "age", "aged", "aged_peer", "dhcpv4_expires_after", "dhcpv4_ip",
			"dhcpv4_server_id", "dhcpv4_status", "dynamic", "external", "local", "on_interface", "remote_ip"),
		MetaSetUnsetFields: PropSetUnsetFields("vid"),

		"bridge": {
			Type:        schema.TypeString,
			Required:    true,
			Description: "The bridge to which the entry belongs.",
		},
		KeyComment:  PropCommentRw,
		KeyDisabled: PropDisabledRw,
		KeyInterface: {
			Type:        schema.TypeString,
			Required:    true,
			Description: "The bridge port through which traffic for this MAC address is forwarded.",
		},
		KeyInvalid: {
			Type:         schema.TypeBool,
			Computed:     true,
			ComputedWhen: []string{"bridge", KeyDisabled, KeyInterface, "vid"},
			Description: "Whether RouterOS considers the entry invalid, for example because its interface has been " +
				"removed or is not a member of the VLAN in `vid`.",
		},
		KeyMacAddress: {
			Type:         schema.TypeString,
			Required:     true,
			ValidateFunc: validation.IsMACAddress,
			StateFunc:    bridgeHostMacAddress,
			Description:  "The MAC address of the host, in upper or lower case.",
		},
		"vid": {
			Type:         schema.TypeInt,
			Optional:     true,
			ValidateFunc: validation.IntBetween(1, 4094),
			Description: "The VLAN ID to which the entry applies. The bridge needs `vlan_filtering` and the interface has " +
				"to be a member of this VLAN. Otherwise RouterOS adds the entry but marks it as `invalid`.",
		},
	}

	// The SDK applies StateFunc to the state only, so the value to send still has the notation of the configuration.
	serialize := func(d *schema.ResourceData) MikrotikItem {
		item, _ := TerraformResourceDataToMikrotik(resSchema, d)
		item["mac-address"] = bridgeHostMacAddress(item["mac-address"])

		return item
	}

	// readStatic returns the entry with the ID from the state. It returns nil if there is none or if it is a learned one.
	readStatic := func(d *schema.ResourceData, m interface{}) (MikrotikItem, error) {
		res, err := ReadItems(&ItemId{Id, d.Id()}, path, m.(Client))
		if err != nil || len(*res) == 0 || BoolFromMikrotikJSON((*res)[0][KeyDynamic]) {
			return nil, err
		}

		return (*res)[0], nil
	}

	read := func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		item, err := readStatic(d, m)
		if err != nil {
			ColorizedDebug(ctx, fmt.Sprintf(ErrorMsgGet, err))
			return diag.FromErr(err)
		}
		if item == nil {
			d.SetId("")
			return nil
		}

		// MikrotikResourceDataToTerraform keeps the state of a property that the reply does not contain, and an empty
		// number is an error there. A value that was removed outside Terraform has to show up in the plan.
		for _, name := range []string{KeyComment, "vid"} {
			if item[name] != "" {
				continue
			}
			delete(item, name)
			if _, ok := d.GetOk(name); ok {
				if err := d.Set(name, nil); err != nil {
					return diag.FromErr(err)
				}
			}
		}
		if _, ok := item[KeyInvalid]; !ok {
			item[KeyInvalid] = "false"
		}

		return MikrotikResourceDataToTerraform(item, resSchema, d)
	}

	return &schema.Resource{
		CreateContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			res, err := CreateItem(ctx, serialize(d), path, m.(Client))
			if err != nil {
				ColorizedDebug(ctx, fmt.Sprintf(ErrorMsgPut, err))
				return diag.FromErr(err)
			}

			// Only the reply tells which entry is the new one: a learned entry can have the same address.
			id := res.GetID(Id)
			if id == "" {
				return diag.Errorf("RouterOS did not return the ID of the new %s entry", path)
			}
			d.SetId(id)

			if diags := read(ctx, d, m); diags.HasError() || d.Id() != "" {
				return diags
			}

			return diag.Errorf("the new %s entry %s does not exist or is dynamic", path, id)
		},
		ReadContext: read,
		UpdateContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			current, err := readStatic(d, m)
			if err == nil && current == nil {
				err = errorNoLongerExists
			}
			if err == nil {
				_, err = UpdateItem(&ItemId{Id, d.Id()}, path, serialize(d), m.(Client))
			}
			if err != nil {
				ColorizedDebug(ctx, fmt.Sprintf(ErrorMsgPatch, err))
				return diag.FromErr(err)
			}

			return read(ctx, d, m)
		},
		DeleteContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			current, err := readStatic(d, m)
			if err != nil {
				ColorizedDebug(ctx, fmt.Sprintf(ErrorMsgDelete, err))
				return diag.FromErr(err)
			}
			if current == nil {
				d.SetId("")
				return diag.Diagnostics{{Severity: diag.Warning, Summary: errorNoLongerExists.Error()}}
			}

			return ResourceDelete(ctx, resSchema, d, m)
		},
		Importer: &schema.ResourceImporter{
			StateContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) ([]*schema.ResourceData, error) {
				imported, err := ImportStateCustomContext(resSchema)(ctx, d, m)
				if err != nil {
					return nil, err
				}

				res, err := ReadItems(&ItemId{Id, d.Id()}, path, m.(Client))
				if err != nil {
					return nil, err
				}
				if len(*res) > 0 && BoolFromMikrotikJSON((*res)[0][KeyDynamic]) {
					item := (*res)[0]
					return nil, fmt.Errorf("cannot import the %s entry %s (mac-address=%s, bridge=%s): it is dynamic, and "+
						"routeros_interface_bridge_host only manages static entries", path, d.Id(), item["mac-address"], item["bridge"])
				}

				return imported, nil
			},
		},

		Schema: resSchema,
	}
}

// bridgeHostMacAddress converts an address to the notation RouterOS prints, so that another one does not cause a diff.
func bridgeHostMacAddress(v interface{}) string {
	mac, err := net.ParseMAC(v.(string))
	if err != nil {
		return v.(string)
	}

	return strings.ToUpper(mac.String())
}
