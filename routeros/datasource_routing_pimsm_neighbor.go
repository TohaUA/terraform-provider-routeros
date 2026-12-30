package routeros

import "github.com/terraform-routeros/terraform-provider-routeros/internal/schema"

// https://manual.mikrotik.com/docs/7.25/cli-reference/routing/pimsm/neighbor/
func DatasourceRoutingPimsmNeighbors() *schema.Resource {
	return newAPI725Datasource("/routing/pimsm/neighbor", false)
}
