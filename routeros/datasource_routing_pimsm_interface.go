package routeros

import "github.com/terraform-routeros/terraform-provider-routeros/internal/schema"

// https://manual.mikrotik.com/docs/7.25/cli-reference/routing/pimsm/interface/
func DatasourceRoutingPimsmInterfaces() *schema.Resource {
	return newAPI725Datasource("/routing/pimsm/interface", false)
}
