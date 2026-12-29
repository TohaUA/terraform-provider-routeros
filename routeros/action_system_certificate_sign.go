package routeros

import (
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/action/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// https://manual.mikrotik.com/docs/7.25/cli-reference/certificate/sign/
type systemCertificateSignAction struct{ routerAction }

type systemCertificateSignActionModel struct {
	Certificate types.String `tfsdk:"certificate"`
	CA          types.String `tfsdk:"ca"`
	CACRLHost   types.String `tfsdk:"ca_crl_host"`
	Name        types.String `tfsdk:"name"`
	Timeout     types.String `tfsdk:"timeout"`
}

const systemCertificateSignTimeout = "5m"

func newSystemCertificateSignAction() action.Action { return &systemCertificateSignAction{} }

func (*systemCertificateSignAction) Metadata(_ context.Context, req action.MetadataRequest, resp *action.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_system_certificate_sign"
}

func (*systemCertificateSignAction) Schema(_ context.Context, _ action.SchemaRequest, resp *action.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Generates the key of a certificate template on the router and signs it (`/certificate/sign`).",
		Attributes: map[string]schema.Attribute{
			"certificate": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Name of the certificate template. A certificate that is already signed is an error.",
				Validators:          []validator.String{notEmptyValidator{}},
			},
			"ca": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Name of the certificate authority on the router that signs the template. Without it, " +
					"the certificate is self-signed.",
				Validators: []validator.String{notEmptyValidator{}},
			},
			"ca_crl_host": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Address at which a certificate authority publishes its revocation list. Use it when " +
					"signing an authority.",
				Validators: []validator.String{notEmptyValidator{}},
			},
			"name": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "New name for the signed certificate. Without it, the certificate keeps the name of the " +
					"template. Leave it out for a template that a `routeros_system_certificate` resource manages, or the " +
					"next plan changes the name back.",
				Validators: []validator.String{notEmptyValidator{}},
			},
			"timeout": timeoutAttribute(systemCertificateSignTimeout, restLimitNote),
		},
	}
}

func (a *systemCertificateSignAction) Invoke(ctx context.Context, req action.InvokeRequest, resp *action.InvokeResponse) {
	var data systemCertificateSignActionModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel, client := a.start(ctx, data.Timeout, systemCertificateSignTimeout, &resp.Diagnostics)
	if client == nil {
		return
	}
	defer cancel()

	const command = "/certificate/sign"
	name := data.Certificate.ValueString()

	template, err := findCertificate(ctx, client, "name", name)
	switch {
	case err != nil:
		resp.Diagnostics.AddError("Failed to read the certificate", fmt.Sprintf("%s did not run: %s", command, err))
		return
	case template == nil:
		resp.Diagnostics.AddError("Certificate not found", fmt.Sprintf("The router has no certificate %q.", name))
		return
	case template["fingerprint"] != "":
		resp.Diagnostics.AddError("Nothing to sign", fmt.Sprintf("The certificate %q is already signed.", name))
		return
	}

	args := MikrotikItem{"number": template[".id"]}
	for argument, value := range map[string]types.String{"ca": data.CA, "ca-crl-host": data.CACRLHost, "name": data.Name} {
		if !value.IsNull() {
			args[argument] = value.ValueString()
		}
	}

	sendProgress(ctx, resp, "Signing %s", name)
	rows, cmdErr := runCommand(ctx, client, command, args)
	if cmdErr != nil && commandStateOf(cmdErr) != commandUnknown {
		addCommandError(ctx, &resp.Diagnostics, command, cmdErr)
		return
	}

	// The certificate itself tells the result, even if the reply was lost.
	waitCtx := ctx
	if cmdErr == nil {
		var cancelWait context.CancelFunc
		waitCtx, cancelWait = context.WithTimeout(ctx, resultGracePeriod)
		defer cancelWait()
	}
	if cmdErr != nil {
		client.dropConnections()
	}
	var signed MikrotikItem
	err = waitUntil(waitCtx, time.Second, func() (bool, error) {
		readCtx, cancelRead := context.WithTimeout(waitCtx, lookupTimeout)
		defer cancelRead()
		signed, err = findCertificate(readCtx, client, ".id", template[".id"])
		return err == nil && signed["fingerprint"] != "", nil
	})
	switch {
	case err == nil:
		sendProgress(ctx, resp, "Signed %s, fingerprint %s", signed["name"], signed["fingerprint"])
	case cmdErr != nil:
		addCommandError(ctx, &resp.Diagnostics, command, cmdErr)
	default:
		resp.Diagnostics.AddError("The certificate is not signed", fmt.Sprintf(
			"%s ended without an error, but %q has no fingerprint. The last progress it reported: %q", command, name, lastValue(rows, "progress")))
	}
}

// findCertificate returns nil if there is no such certificate.
func findCertificate(ctx context.Context, client contextClient, property, value string) (MikrotikItem, error) {
	certificates, err := ReadItemsFilteredWithProplist(nil, []string{".id", "name", "fingerprint"}, "/certificate", client.withContext(ctx))
	if err != nil {
		return nil, err
	}
	for _, certificate := range *certificates {
		if certificate[property] == value {
			return certificate, nil
		}
	}

	return nil, nil
}
