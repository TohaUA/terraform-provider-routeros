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
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// https://manual.mikrotik.com/docs/cli-reference/interface/wifi/registration-table/
type interfaceWifiRegistrationTableRemoveAction struct{ routerAction }

type interfaceWifiRegistrationTableRemoveActionModel struct {
	MACAddress types.String `tfsdk:"mac_address"`
	Interface  types.String `tfsdk:"interface"`
	ID         types.String `tfsdk:"id"`
	Timeout    types.String `tfsdk:"timeout"`
}

const (
	wifiRegistrationTable        = "/interface/wifi/registration-table"
	wifiRegistrationTableRemove  = wifiRegistrationTable + "/remove"
	wifiRegistrationTableTimeout = "1m"
)

var _ action.ActionWithValidateConfig = (*interfaceWifiRegistrationTableRemoveAction)(nil)

func newInterfaceWifiRegistrationTableRemoveAction() action.Action {
	return &interfaceWifiRegistrationTableRemoveAction{}
}

func (*interfaceWifiRegistrationTableRemoveAction) Metadata(_ context.Context, req action.MetadataRequest, resp *action.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_interface_wifi_registration_table_remove"
}

func (*interfaceWifiRegistrationTableRemoveAction) Schema(_ context.Context, _ action.SchemaRequest, resp *action.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Disconnects a Wi-Fi client by removing it from the registration table (`" + wifiRegistrationTableRemove + "`).",
		Attributes: map[string]schema.Attribute{
			"mac_address": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "MAC address of the client, as in the `mac_address` of the registration table. For a client " +
					"with Multi-Link Operation (MLO), one of its `mld_link_addresses` works too. Upper and lower case are the " +
					"same, and so are the notations `aa-bb-cc-dd-ee-ff`, `aabb.ccdd.eeff` and `aabbccddeeff`. The action removes " +
					"every entry with this address. Exactly one of `mac_address` and `id` is required.",
			},
			"interface": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Name of the Wi-Fi interface. With it, the action removes the client only from this " +
					"interface. For a client with MLO, this is the MLD interface or the radio interface of any of its links: the " +
					"client has one entry, so the action ends the connection on all links. Needs `mac_address`.",
				Validators: []validator.String{notEmptyValidator{}},
			},
			"id": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "RouterOS `.id` of one entry, for example `*1A`. An entry exists only while the client is " +
					"connected, so prefer `mac_address` unless the ID was read in the same run. Conflicts with `mac_address` " +
					"and `interface`.",
			},
			"timeout": timeoutAttribute(wifiRegistrationTableTimeout, ""),
		},
	}
}

func (*interfaceWifiRegistrationTableRemoveAction) ValidateConfig(ctx context.Context, req action.ValidateConfigRequest, resp *action.ValidateConfigResponse) {
	var data interfaceWifiRegistrationTableRemoveActionModel
	// An action without a config block has a null configuration, which Get rejects.
	if !req.Config.Raw.IsNull() {
		resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	}
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(data.checkSelection()...)
	}
}

func (m interfaceWifiRegistrationTableRemoveActionModel) checkSelection() (diags diag.Diagnostics) {
	known := func(value types.String) bool { return !value.IsNull() && !value.IsUnknown() }

	if known(m.MACAddress) && normalizeMAC(m.MACAddress.ValueString()) == "" {
		diags.AddAttributeError(path.Root("mac_address"), "Invalid Attribute Value",
			"mac_address must be a 48-bit MAC address such as AA:BB:CC:DD:EE:FF, got: "+m.MACAddress.String())
	}
	// Any other text matches no entry, and that counts as a success.
	if known(m.ID) && !strings.HasPrefix(m.ID.ValueString(), "*") {
		diags.AddAttributeError(path.Root("id"), "Invalid Attribute Value",
			"id must be a RouterOS .id such as *1A, got: "+m.ID.String())
	}

	switch {
	case m.MACAddress.IsNull() && m.ID.IsNull():
		diags.AddError("Missing client", "Set mac_address, with or without interface, or set id.")
	case known(m.ID) && known(m.MACAddress):
		diags.AddAttributeError(path.Root("id"), "Conflicting attributes", "id cannot be used with mac_address.")
	case known(m.ID) && known(m.Interface):
		diags.AddAttributeError(path.Root("interface"), "Conflicting attributes", "interface cannot be used with id.")
	}

	return diags
}

// selection returns what an entry has to match, and the same as text.
func (m interfaceWifiRegistrationTableRemoveActionModel) selection() (matches func(MikrotikItem) bool, text string) {
	if !m.ID.IsNull() {
		id := m.ID.ValueString()
		return func(entry MikrotikItem) bool { return strings.EqualFold(entry[".id"], id) }, ".id " + id
	}

	mac, onInterface := normalizeMAC(m.MACAddress.ValueString()), m.Interface.ValueString()
	text = "MAC address " + mac
	if onInterface != "" {
		text += " on " + onInterface
	}

	// A client with Multi-Link Operation has one entry, with the MLD interface and the address of the client there. Only the
	// mld- lists name its links. https://manual.mikrotik.com/docs/wireless/wifi/multi-link-operation/
	return func(entry MikrotikItem) bool {
		links := strings.Split(strings.ToUpper(entry["mld-link-addresses"]), ",")
		radios := strings.Split(entry["mld-interfaces"], ",")

		return (strings.EqualFold(entry["mac-address"], mac) || slices.Contains(links, mac)) &&
			(onInterface == "" || entry["interface"] == onInterface || slices.Contains(radios, onInterface))
	}, text
}

func (a *interfaceWifiRegistrationTableRemoveAction) Invoke(ctx context.Context, req action.InvokeRequest, resp *action.InvokeResponse) {
	var data interfaceWifiRegistrationTableRemoveActionModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel, client := a.start(ctx, data.Timeout, wifiRegistrationTableTimeout, &resp.Diagnostics)
	if client == nil {
		return
	}
	defer cancel()

	matches, text := data.selection()
	entries, err := findWifiClients(ctx, client, matches)
	switch {
	case err != nil:
		resp.Diagnostics.AddError("Failed to read the registration table", fmt.Sprintf("%s did not run: %s", wifiRegistrationTableRemove, err))
		return
	case len(entries) == 0:
		sendProgress(ctx, resp, "Nothing to remove: the registration table has no entry with %s", text)
		return
	}

	// After a failure, the others still get their attempt. Each error names its entry and tells whether its command ran.
	for _, entry := range entries {
		removeWifiClient(ctx, client, entry, resp)
	}
}

// removeWifiClient sends one command for one entry. An entry that is gone is a success, whatever became of the command:
// the client can leave after the lookup, and the reply can get lost after the removal.
func removeWifiClient(ctx context.Context, client contextClient, entry MikrotikItem, resp *action.InvokeResponse) {
	name := entry["mac-address"] + " on " + entry["interface"]

	_, cmdErr := runCommand(ctx, client, wifiRegistrationTableRemove, MikrotikItem{".id": entry[".id"]})
	if cmdErr == nil {
		sendProgress(ctx, resp, "Removed %s", name)
		return
	}

	if commandStateOf(cmdErr) == commandUnknown {
		client.dropConnections()
	}
	readCtx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	left, err := findWifiClients(readCtx, client, func(row MikrotikItem) bool { return row[".id"] == entry[".id"] })
	if err == nil && len(left) == 0 {
		sendProgress(ctx, resp, "The entry of %s is no longer in the registration table", name)
		return
	}
	addCommandError(ctx, &resp.Diagnostics, wifiRegistrationTableRemove+" for "+name, cmdErr)
}

func findWifiClients(ctx context.Context, client contextClient, matches func(MikrotikItem) bool) ([]MikrotikItem, error) {
	properties := []string{".id", "interface", "mac-address", "mld-interfaces", "mld-link-addresses"}
	entries, err := ReadItemsFilteredWithProplist(nil, properties, wifiRegistrationTable, client.withContext(ctx))
	if err != nil {
		return nil, err
	}

	var found []MikrotikItem
	for _, entry := range *entries {
		if matches(entry) {
			found = append(found, entry)
		}
	}

	return found, nil
}
