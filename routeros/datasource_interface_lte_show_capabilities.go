package routeros

import "github.com/terraform-routeros/terraform-provider-routeros/internal/schema"

// https://manual.mikrotik.com/docs/7.25/cli-reference/interface/lte/show-capabilities/
func DatasourceInterfaceLteCapabilities() *schema.Resource {
	return newAPI725Datasource("/interface/lte/show-capabilities", true)
}
