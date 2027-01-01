package routeros

import (
	"context"
	"fmt"
	"slices"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
  {
    ".id": "*1",
    "dont-require-permissions": "false",
    "invalid": "false",
    "last-started": "jan/13/2023 00:16:01",
    "name": "unreg_died",
    "owner": "admin",
    "policy": "read,write,policy,password,sensitive",
    "run-count": "47",
    "source": ":log info \"TEST\";\r\n"
  }
*/

// ResourceSystemScript https://manual.mikrotik.com/docs/cli-reference/system/script/
func ResourceSystemScript() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/system/script"),
		MetaId:           PropId(Id),
		MetaSkipFields:   PropSkipFields("launch_trigger"),

		KeyComment: PropCommentRw,
		"dont_require_permissions": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "Bypass permissions check when the script is being executed, useful when scripts are being executed " +
				"from services that have limited permissions, such as Netwatch.",
		},
		KeyInvalid: PropInvalidRo,
		"last_started": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Date and time when the script was last invoked.",
		},
		KeyName: PropName("Name of the script."),
		"owner": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"policy": {
			Type:     schema.TypeSet,
			Computed: true,
			Optional: true,
			Elem: &schema.Schema{
				Type: schema.TypeString,
				ValidateFunc: validation.StringInSlice([]string{"ftp", "reboot", "read", "write", "policy", "test",
					"password", "sniff", "sensitive"}, false),
			},
			Description: `List of applicable policies:
	* ftp - Policy that grants full rights to log in remotely via FTP, to read/write/erase files and to transfer files from/to the router. Should be used together with read/write policies.  
	* password - Policy that grants rights to change the password.  
	* policy - Policy that grants user management rights. Should be used together with the write policy. Allows also to see global variables created by other users (requires also 'test' policy).  
	* read - Policy that grants read access to the router's configuration. All console commands that do not alter router's configuration are allowed. Doesn't affect FTP.  
	* reboot - Policy that allows rebooting the router.  
	* sensitive - Policy that grants rights to change "hide sensitive" option, if this policy is disabled sensitive information is not displayed.  
	* sniff - Policy that grants rights to use packet sniffer tool.  
	* test - Policy that grants rights to run ping, traceroute, bandwidth-test, wireless scan, snooper, and other test commands.  
	* write - Policy that grants write access to the router's configuration, except for user management. This policy does not allow to read the configuration, so make sure to enable read policy as well.  
policy = ["ftp", "read", "write"]
`,
		},
		"launch_trigger": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Changing the attribute value causes the script to run. While it is set, every other change of the resource runs the " +
				"script too. The apply waits for the script, and fails if the script does.",
		},
		"run_count": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "This counter is incremented each time the script is executed.",
		},
		"source": {
			Type:             schema.TypeString,
			Required:         true,
			Description:      "Script source code. It is not marked sensitive, so a secret embedded in the script appears in plan output, state and debug logs.",
			DiffSuppressFunc: TextBlockEqual,
		},
	}

	return &schema.Resource{
		CreateContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			diags := ResourceCreate(ctx, resSchema, d, m)
			if diags.HasError() {
				return diags
			}

			diags = launchScript(ctx, d, m)
			return append(ResourceRead(ctx, resSchema, d, m), diags...)
		},

		ReadContext: DefaultRead(resSchema),
		UpdateContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			diags := ResourceUpdate(ctx, resSchema, d, m)
			if diags.HasError() {
				return diags
			}

			diags = launchScript(ctx, d, m)
			return append(ResourceRead(ctx, resSchema, d, m), diags...)
		},

		DeleteContext: DefaultDelete(resSchema),

		// With a launch_trigger, every update runs the script.
		CustomizeDiff: func(_ context.Context, d *schema.ResourceDiff, _ interface{}) error {
			runs := d.Get("launch_trigger").(string) != "" || !d.NewValueKnown("launch_trigger")
			// HasChange does not see a change from null to unknown.
			changes := slices.ContainsFunc([]string{KeyComment, "dont_require_permissions", "launch_trigger", KeyName, "policy", "source"},
				func(name string) bool { return d.HasChange(name) || !d.NewValueKnown(name) })
			if d.Id() == "" || !runs || !changes {
				return nil
			}
			for _, name := range []string{"last_started", "run_count"} {
				if err := d.SetNewComputed(name); err != nil {
					return err
				}
			}
			return nil
		},

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		Schema: resSchema,
	}
}

// launchScript runs the script if it has a launch_trigger. After an error the state does not keep the trigger of this apply, so the
// next one tries again.
func launchScript(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
	if d.Get("launch_trigger").(string) == "" {
		return nil
	}
	err := m.(Client).SendRequest(crudExecute, &URL{Path: "/system/script/run"}, MikrotikItem{Id.String(): d.Id()}, nil)
	if err == nil {
		return nil
	}
	if commandStateOf(err) == commandUnknown {
		return diag.Diagnostics{{
			Severity: diag.Warning,
			Summary:  "The result of the script is unknown",
			Detail: fmt.Sprintf("RouterOS got the command to run the script %q, but did not report the end of it: %s. The script can still "+
				"be running. It does not run again until launch_trigger or another argument changes.", d.Get(KeyName), commandCause(err)),
		}}
	}

	var before any // also if the trigger is the same: a change of another argument has run the script
	if old, now := d.GetChange("launch_trigger"); old != now && old != "" {
		before = old
	}
	diags := diag.Errorf("the script %q is saved, but running it failed: %s", d.Get(KeyName), commandCause(err))
	if err := d.Set("launch_trigger", before); err != nil {
		diags = append(diags, diag.FromErr(err)...)
	}
	return diags
}
