package routeros

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/action/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// https://manual.mikrotik.com/docs/cli-reference/interface/wifi/radio/provision/
type interfaceWifiRadioProvisionAction struct{ routerAction }

type interfaceWifiRadioProvisionActionModel struct {
	RadioMACs types.Set    `tfsdk:"radio_macs"`
	IDs       types.Set    `tfsdk:"ids"`
	Timeout   types.String `tfsdk:"timeout"`
}

const (
	wifiRadio                 = "/interface/wifi/radio"
	wifiRadioProvision        = wifiRadio + "/provision"
	wifiRadioProvisionTimeout = "1m"
)

var _ action.ActionWithValidateConfig = (*interfaceWifiRadioProvisionAction)(nil)

func newInterfaceWifiRadioProvisionAction() action.Action {
	return &interfaceWifiRadioProvisionAction{}
}

func (*interfaceWifiRadioProvisionAction) Metadata(_ context.Context, req action.MetadataRequest, resp *action.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_interface_wifi_radio_provision"
}

func (*interfaceWifiRadioProvisionAction) Schema(_ context.Context, _ action.SchemaRequest, resp *action.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Provisions Wi-Fi radios again, for example the radios of a CAPsMAN manager (`" + wifiRadioProvision + "`).",
		Attributes: map[string]schema.Attribute{
			"radio_macs": schema.SetAttribute{
				Optional:    true,
				ElementType: types.StringType,
				MarkdownDescription: "MAC addresses of the radios, as in the `radio_mac` of the `routeros_interface_wifi_radios` " +
					"data source. Upper and lower case are the same, and so are the notations `aa-bb-cc-dd-ee-ff`, " +
					"`aabb.ccdd.eeff` and `aabbccddeeff`. Exactly one of `radio_macs` and `ids` is required, with at least one value.",
			},
			"ids": schema.SetAttribute{
				Optional:    true,
				ElementType: types.StringType,
				MarkdownDescription: "RouterOS `.id` values of the radios, for example `*1A`. Prefer `radio_macs` unless the IDs " +
					"were read in the same run. Conflicts with `radio_macs`.",
			},
			"timeout": timeoutAttribute(wifiRadioProvisionTimeout, ""),
		},
	}
}

func (*interfaceWifiRadioProvisionAction) ValidateConfig(ctx context.Context, req action.ValidateConfigRequest, resp *action.ValidateConfigResponse) {
	var data interfaceWifiRadioProvisionActionModel
	// An action without a config block has a null configuration, which Get rejects.
	if !req.Config.Raw.IsNull() {
		resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	}
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(data.checkSelection()...)
	}
}

func (m interfaceWifiRadioProvisionActionModel) checkSelection() (diags diag.Diagnostics) {
	check := func(name string, set types.Set, valid func(string) bool, want string) {
		if set.IsNull() || set.IsUnknown() {
			return
		}
		if len(set.Elements()) == 0 {
			diags.AddAttributeError(path.Root(name), "Missing radio", name+" must have at least one value.")
		}
		for _, element := range set.Elements() {
			value, ok := element.(types.String)
			if ok && !value.IsUnknown() && !valid(value.ValueString()) {
				diags.AddAttributeError(path.Root(name), "Invalid Attribute Value", name+" must contain "+want+", got: "+value.String())
			}
		}
	}
	check("radio_macs", m.RadioMACs, func(value string) bool { return normalizeMAC(value) != "" },
		"48-bit MAC addresses such as AA:BB:CC:DD:EE:FF")
	check("ids", m.IDs, func(value string) bool { return strings.HasPrefix(value, "*") }, "RouterOS .id values such as *1A")

	known := func(set types.Set) bool { return !set.IsNull() && !set.IsUnknown() }
	switch {
	case m.RadioMACs.IsNull() && m.IDs.IsNull():
		diags.AddError("Missing radio", "Set radio_macs or ids. The action does not provision all radios by default.")
	case known(m.RadioMACs) && known(m.IDs):
		diags.AddAttributeError(path.Root("ids"), "Conflicting attributes", "ids cannot be used with radio_macs.")
	}

	return diags
}

// selection returns the property that selects the radios and the values it must have.
func (m interfaceWifiRadioProvisionActionModel) selection(ctx context.Context) (property string, values []string, diags diag.Diagnostics) {
	if !m.IDs.IsNull() {
		diags = m.IDs.ElementsAs(ctx, &values, false)
		return ".id", values, diags
	}

	diags = m.RadioMACs.ElementsAs(ctx, &values, false)
	for i, value := range values {
		values[i] = normalizeMAC(value)
	}

	return "radio-mac", values, diags
}

func (a *interfaceWifiRadioProvisionAction) Invoke(ctx context.Context, req action.InvokeRequest, resp *action.InvokeResponse) {
	var data interfaceWifiRadioProvisionActionModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	property, values, diags := data.selection(ctx)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel, client := a.start(ctx, data.Timeout, wifiRadioProvisionTimeout, &resp.Diagnostics)
	if client == nil {
		return
	}
	defer cancel()

	radios, missing, err := findWifiRadios(ctx, client, property, values)
	switch {
	case err != nil:
		resp.Diagnostics.AddError("Failed to read the radios", fmt.Sprintf("%s did not run: %s", wifiRadioProvision, err))
		return
	case len(missing) != 0:
		resp.Diagnostics.AddError("Radio not found", fmt.Sprintf("%s did not run for any radio: the router has no radio with %s %s.",
			wifiRadioProvision, property, strings.Join(missing, ", ")))
		return
	}

	// After a failure, the others still get their attempt. Each error names its radio and tells whether its command ran.
	for _, radio := range radios {
		name := radio["radio-mac"] + " (" + radio[".id"] + ")"

		// The console takes the radios as its unnamed argument, which the API calls numbers.
		// https://manual.mikrotik.com/docs/developer-guides/rest-api/
		if _, err := runCommand(ctx, client, wifiRadioProvision, MikrotikItem{"numbers": radio[".id"]}); err != nil {
			if commandStateOf(err) == commandUnknown {
				client.dropConnections()
			}
			addCommandError(ctx, &resp.Diagnostics, wifiRadioProvision+" for "+name, err)
			continue
		}
		sendProgress(ctx, resp, "Provisioned radio %s", name)
	}
}

// findWifiRadios returns each selected radio once, and the values that no radio has.
func findWifiRadios(ctx context.Context, client contextClient, property string, values []string) (found []MikrotikItem, missing []string, err error) {
	radios, err := ReadItemsFilteredWithProplist(nil, []string{".id", "radio-mac"}, wifiRadio, client.withContext(ctx))
	if err != nil {
		return nil, nil, err
	}

	for _, radio := range *radios {
		if slices.ContainsFunc(values, func(value string) bool { return strings.EqualFold(radio[property], value) }) {
			found = append(found, radio)
		}
	}
	for _, value := range values {
		if !slices.ContainsFunc(found, func(radio MikrotikItem) bool { return strings.EqualFold(radio[property], value) }) {
			missing = append(missing, value)
		}
	}

	return found, missing, nil
}
