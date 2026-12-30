package routeros

import (
	"context"
	"errors"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-go/tfprotov5"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

const localResourcePath = "local"

var errNoHostURL = errors.New("hosturl is not set. Set it in the provider block or in ROS_HOSTURL. " +
	"Only routeros_mac_bootstrap, routeros_mndp_neighbors and resources that never contact a router work without it")

// unconfiguredClient takes the place of a client when the provider has no hosturl.
type unconfiguredClient struct {
	extra *ExtraParams
}

func (c *unconfiguredClient) GetExtraParams() *ExtraParams { return c.extra }

func (c *unconfiguredClient) GetTransport() TransportType { return TransportREST }

func (c *unconfiguredClient) SendRequest(crudMethod, *URL, MikrotikItem, interface{}) error {
	return errNoHostURL
}

// clientWithoutConnection returns nil, nil when NewClient has to connect. An unknown value reads as an empty string too,
// but it is not a missing one.
func clientWithoutConnection(d *schema.ResourceData) (interface{}, diag.Diagnostics) {
	missing := func(name string) bool {
		raw, diags := d.GetRawConfigAt(cty.GetAttrPath(name))
		return d.Get(name).(string) == "" && (diags.HasError() || raw.IsKnown())
	}

	if missing("hosturl") {
		return &unconfiguredClient{extra: &ExtraParams{
			SuppressSysODelWarn:    d.Get("suppress_syso_del_warn").(bool),
			ResetRemovedAttributes: d.Get("reset_removed_attributes").(bool),
			ResetSettingsOnDestroy: d.Get("reset_settings_on_destroy").(bool),
		}}, nil
	}
	if d.Get("hosturl").(string) != "" && missing("username") {
		return nil, diag.Errorf("username is not set. Set it in the provider block or in ROS_USERNAME")
	}

	return nil, nil
}

// planWithHostURL rejects a resource that needs a router when the provider has no hosturl. Without this check the plan
// of a new resource shows no error, and only the apply fails. A destroy keeps its plan: some need no router.
func (s *sdkServer) planWithHostURL(ctx context.Context, req *tfprotov5.PlanResourceChangeRequest) (*tfprotov5.PlanResourceChangeResponse, error) {
	isDestroy, err := req.ProposedNewState.IsNull()
	if err != nil {
		return nil, err
	}
	if _, ok := s.provider.Meta().(*unconfiguredClient); ok && !isDestroy && !isLocalResource(s.provider.ResourcesMap[req.TypeName]) {
		return &tfprotov5.PlanResourceChangeResponse{Diagnostics: []*tfprotov5.Diagnostic{{
			Severity: tfprotov5.DiagnosticSeverityError,
			Summary:  "Provider not configured",
			Detail:   errNoHostURL.Error(),
		}}}, nil
	}

	return s.ProviderServer.PlanResourceChange(ctx, req)
}

func isLocalResource(r *schema.Resource) bool {
	if r == nil {
		return false
	}
	path := r.SchemaMap()[MetaResourcePath]
	return path != nil && path.Default == localResourcePath
}
