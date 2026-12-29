package routeros

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/action/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// https://manual.mikrotik.com/docs/7.25/cli-reference/system/backup/save/
type systemBackupSaveAction struct{ routerAction }

type systemBackupSaveActionModel struct {
	Name        types.String `tfsdk:"name"`
	Password    types.String `tfsdk:"password"`
	DontEncrypt types.Bool   `tfsdk:"dont_encrypt"`
	Encryption  types.String `tfsdk:"encryption"`
	Timeout     types.String `tfsdk:"timeout"`
}

const (
	systemBackupSaveTimeout = "5m"
	defaultBackupEncryption = "aes-sha256"
)

var _ action.ActionWithValidateConfig = (*systemBackupSaveAction)(nil)

func newSystemBackupSaveAction() action.Action { return &systemBackupSaveAction{} }

func (*systemBackupSaveAction) Metadata(_ context.Context, req action.MetadataRequest, resp *action.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_system_backup_save"
}

func (*systemBackupSaveAction) Schema(_ context.Context, _ action.SchemaRequest, resp *action.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Saves the configuration to a binary backup file on the router (`/system/backup/save`).",
		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Name of the file on the router, without the `.backup` extension that RouterOS adds.",
				Validators:          []validator.String{notEmptyValidator{extension: ".backup"}},
			},
			"password": schema.StringAttribute{
				// An action has no sensitive attributes, and terraform-plugin-framework v1.19 rejects every value of a
				// write-only one during validation. So this can be neither, and Terraform refuses an ephemeral value.
				Optional: true,
				MarkdownDescription: "Password that encrypts the backup. Required unless `dont_encrypt` is `true`. Use a " +
					"sensitive variable: Terraform prints any other value. A saved plan file contains the password in " +
					"readable form.",
				Validators: []validator.String{notEmptyValidator{}},
			},
			"dont_encrypt": schema.BoolAttribute{
				Optional: true,
				MarkdownDescription: "Set to `true` to save the backup without encryption. Everyone who can read the file " +
					"then gets the passwords and keys in it. Conflicts with `password` and `encryption`.",
			},
			"encryption": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Encryption algorithm, `aes-sha256` or `rc4`. RC4 is not secure and only serves older " +
					"RouterOS versions. Defaults to `" + defaultBackupEncryption + "`.",
				Validators: []validator.String{backupEncryptionValidator{}},
			},
			"timeout": timeoutAttribute(systemBackupSaveTimeout, restLimitNote),
		},
	}
}

func (*systemBackupSaveAction) ValidateConfig(ctx context.Context, req action.ValidateConfigRequest, resp *action.ValidateConfigResponse) {
	var data systemBackupSaveActionModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(data.checkEncryption()...)
	}
}

// checkEncryption makes a backup without encryption an explicit choice: RouterOS writes one whenever the password is
// missing.
func (m systemBackupSaveActionModel) checkEncryption() (diags diag.Diagnostics) {
	switch {
	case m.DontEncrypt.IsUnknown():
	case m.DontEncrypt.ValueBool():
		if !m.Password.IsNull() && !m.Password.IsUnknown() {
			diags.AddAttributeError(path.Root("password"), "Conflicting attributes", "password cannot be used with dont_encrypt = true.")
		}
		if !m.Encryption.IsNull() && !m.Encryption.IsUnknown() {
			diags.AddAttributeError(path.Root("encryption"), "Conflicting attributes", "encryption cannot be used with dont_encrypt = true.")
		}
	case m.Password.IsNull():
		diags.AddAttributeError(path.Root("password"), "Missing password",
			"Without a password, RouterOS saves the backup unencrypted. Set password, or dont_encrypt = true if that is "+
				"intended.")
	}

	return diags
}

func (a *systemBackupSaveAction) Invoke(ctx context.Context, req action.InvokeRequest, resp *action.InvokeResponse) {
	var data systemBackupSaveActionModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// The values that were unknown during the validation are final now.
	resp.Diagnostics.Append(data.checkEncryption()...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel, client := a.start(ctx, data.Timeout, systemBackupSaveTimeout, &resp.Diagnostics)
	if client == nil {
		return
	}
	defer cancel()

	name, password := data.Name.ValueString(), data.Password.ValueString()
	args := MikrotikItem{"name": name, "dont-encrypt": "yes"}
	if !data.DontEncrypt.ValueBool() {
		args = MikrotikItem{"name": name, "password": password, "encryption": defaultBackupEncryption}
		if !data.Encryption.IsNull() {
			args["encryption"] = data.Encryption.ValueString()
		}
	}
	a.writeFile(ctx, client, "/system/backup/save", args, name+".backup", resp, password)
}

type backupEncryptionValidator struct{}

func (backupEncryptionValidator) Description(context.Context) string {
	return "value must be aes-sha256 or rc4"
}

func (v backupEncryptionValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v backupEncryptionValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if value := req.ConfigValue.ValueString(); value != "aes-sha256" && value != "rc4" {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid Attribute Value",
			"The "+v.Description(ctx)+", got: "+req.ConfigValue.String())
	}
}
