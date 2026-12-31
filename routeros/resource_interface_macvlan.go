package routeros

import (
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

// ResourceInterfaceMacVlan https://manual.mikrotik.com/docs/bridging-and-switching/macvlan/
func ResourceInterfaceMacVlan() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/interface/macvlan"),
		MetaId:           PropId(Id),

		KeyArp:                     PropArpRw,
		KeyArpTimeout:              PropArpTimeoutRw,
		KeyComment:                 PropCommentRw,
		KeyDisabled:                PropDisabledRw,
		KeyInterface:               PropInterfaceRw,
		KeyLoopProtect:             PropLoopProtectRw,
		KeyLoopProtectDisableTime:  PropLoopProtectDisableTimeRw,
		KeyLoopProtectSendInterval: PropLoopProtectSendIntervalRw,
		"loop_protect_status": {
			Type:             schema.TypeBool,
			Optional:         true,
			Description:      "Loop protect status",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"mode": {
			Type:     schema.TypeString,
			Optional: true,
			Default:  "bridge",
			Description: "Sets MACVLAN interface mode:\n  *	private - does not allow communication between MACVLAN " +
				"instances on the same parent interface.\n  * bridge - allows communication between MACVLAN instances on " +
				"the same parent interface.",
			ValidateFunc: validation.StringInSlice([]string{"private", "bridge"}, true),
		},
		KeyMtu:     PropMtuRw(),
		KeyRunning: PropRunningRo,
		KeyMacAddress: PropMacAddressRw(
			`Static MAC address of the interface. A randomly generated MAC address will be assigned when not specified.`,
			false,
		),
		KeyL2Mtu: computedWhen(PropL2MtuRo, KeyInterface),
		KeyName:  PropNameForceNewRw,
	}

	addAPI725Fields(resSchema)
	return &schema.Resource{
		CreateContext: DefaultCreate(resSchema),
		ReadContext:   DefaultRead(resSchema),
		UpdateContext: DefaultUpdate(resSchema),
		DeleteContext: DefaultDelete(resSchema),
		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},
		Schema: resSchema,
	}
}
