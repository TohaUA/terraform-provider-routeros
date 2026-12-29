package routeros

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/action/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// https://manual.mikrotik.com/docs/getting-started/configuration-management/
type exportAction struct{ routerAction }

type exportActionModel struct {
	File          types.String `tfsdk:"file"`
	ShowSensitive types.Bool   `tfsdk:"show_sensitive"`
	Timeout       types.String `tfsdk:"timeout"`
}

const exportTimeout = "5m"

func newExportAction() action.Action { return &exportAction{} }

func (*exportAction) Metadata(_ context.Context, req action.MetadataRequest, resp *action.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_export"
}

func (*exportAction) Schema(_ context.Context, _ action.SchemaRequest, resp *action.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Exports the configuration as RouterOS commands to a file on the router (`/export`).",
		Attributes: map[string]schema.Attribute{
			"file": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Name of the file on the router, without the `.rsc` extension that RouterOS adds." + flashNote,
				Validators:          []validator.String{notEmptyValidator{extension: ".rsc"}},
			},
			"show_sensitive": schema.BoolAttribute{
				Optional: true,
				MarkdownDescription: "Whether the file contains passwords, keys and other secrets, in readable form. RouterOS " +
					"leaves them out without an error if the user lacks the `sensitive` policy. Defaults to `false`.",
			},
			"timeout": timeoutAttribute(exportTimeout, restLimitNote),
		},
	}
}

func (a *exportAction) Invoke(ctx context.Context, req action.InvokeRequest, resp *action.InvokeResponse) {
	var data exportActionModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel, client := a.start(ctx, data.Timeout, exportTimeout, &resp.Diagnostics)
	if client == nil {
		return
	}
	defer cancel()

	// Hiding is the default of RouterOS 7. Asking for it keeps the file safe if that ever changes.
	args := MikrotikItem{"file": data.File.ValueString(), "hide-sensitive": ""}
	if data.ShowSensitive.ValueBool() {
		args = MikrotikItem{"file": data.File.ValueString(), "show-sensitive": ""}
	}
	a.writeFile(ctx, client, "/export", args, data.File.ValueString(), ".rsc", resp)
}
