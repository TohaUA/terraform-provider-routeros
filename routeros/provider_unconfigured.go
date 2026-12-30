package routeros

import (
	"context"
	"errors"
	"strings"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

const localResourcePath = "local"

var errNoHostURL = errors.New("hosturl is not set. Set it in the provider block or in ROS_HOSTURL. " +
	"Only routeros_mac_bootstrap, routeros_mndp_neighbors and resources that never contact a router work without it")

// unconfiguredClient takes the place of a client when the provider has no hosturl, or while a setting is unknown. It never
// connects.
type unconfiguredClient struct {
	extra   *ExtraParams
	unknown []string // the settings that Terraform does not know yet
}

const unknownSettingsDetail = "The provider connects to the router only when all its connection settings are known. " +
	"These values come from something that Terraform has not created or changed yet. " +
	"Apply that part first, for example with terraform apply -target=ADDRESS, and then run Terraform again. " +
	"You can also move it to a separate root module and apply that one first."

// refusal says why there is no connection.
func (c *unconfiguredClient) refusal() (summary, detail string) {
	if len(c.unknown) != 0 {
		return "Provider settings are not known yet: " + strings.Join(c.unknown, ", "), unknownSettingsDetail
	}
	return "Provider not configured", errNoHostURL.Error()
}

func (c *unconfiguredClient) err() error {
	if summary, detail := c.refusal(); len(c.unknown) != 0 {
		return errors.New(summary + ". " + detail)
	}
	return errNoHostURL
}

func (c *unconfiguredClient) GetExtraParams() *ExtraParams { return c.extra }

func (c *unconfiguredClient) GetTransport() TransportType { return TransportREST }

func (c *unconfiguredClient) SendRequest(crudMethod, *URL, MikrotikItem, interface{}) error {
	return c.err()
}

// clientWithoutConnection returns nil, nil when NewClient has to connect. An unknown value reads as an empty string too,
// but it is not a missing one.
func clientWithoutConnection(d *schema.ResourceData) (interface{}, diag.Diagnostics) {
	missing := func(name string) bool {
		raw, diags := d.GetRawConfigAt(cty.GetAttrPath(name))
		return d.Get(name).(string) == "" && (diags.HasError() || raw.IsKnown())
	}

	if missing("hosturl") {
		return &unconfiguredClient{extra: extraParamsWithoutConnection(d)}, nil
	}
	if d.Get("hosturl").(string) != "" && missing("username") {
		return nil, diag.Errorf("username is not set. Set it in the provider block or in ROS_USERNAME")
	}

	return nil, nil
}

func extraParamsWithoutConnection(d *schema.ResourceData) *ExtraParams {
	return &ExtraParams{
		SuppressSysODelWarn:    d.Get("suppress_syso_del_warn").(bool),
		ResetRemovedAttributes: d.Get("reset_removed_attributes").(bool),
		ResetSettingsOnDestroy: d.Get("reset_settings_on_destroy").(bool),
	}
}

// planWithHostURL rejects a resource that needs a router when the provider has no connection. Without this check the plan
// of a new resource shows no error, and only the apply fails. A destroy keeps its plan: it needs no router.
func (s *routerServer) planWithHostURL(ctx context.Context, req *tfprotov6.PlanResourceChangeRequest) (*tfprotov6.PlanResourceChangeResponse, error) {
	isDestroy, err := req.ProposedNewState.IsNull()
	if err != nil {
		return nil, err
	}
	if client, ok := s.provider.Meta().(*unconfiguredClient); ok && !isDestroy && !isLocalResource(s.provider.ResourcesMap[req.TypeName]) {
		summary, detail := client.refusal()
		return &tfprotov6.PlanResourceChangeResponse{Diagnostics: []*tfprotov6.Diagnostic{{
			Severity: tfprotov6.DiagnosticSeverityError,
			Summary:  summary,
			Detail:   detail,
		}}}, nil
	}

	return s.fullProviderServer.PlanResourceChange(ctx, req)
}

func isLocalResource(r *schema.Resource) bool {
	if r == nil {
		return false
	}
	path := r.Schema[MetaResourcePath]
	return path != nil && path.Default == localResourcePath
}
