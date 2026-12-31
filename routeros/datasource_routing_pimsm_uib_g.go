package routeros

import "github.com/terraform-routeros/terraform-provider-routeros/internal/schema"

// https://manual.mikrotik.com/docs/7.25/cli-reference/routing/pimsm/uib-g/
func DatasourceRoutingPimsmUibG() *schema.Resource {
	return newAPI725Datasource("/routing/pimsm/uib-g", false)
}
