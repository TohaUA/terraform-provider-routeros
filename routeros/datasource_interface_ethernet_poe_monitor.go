package routeros

import "github.com/terraform-routeros/terraform-provider-routeros/internal/schema"

// https://manual.mikrotik.com/docs/7.25/cli-reference/interface/ethernet/poe/monitor/
func DatasourceInterfaceEthernetPoeMonitor() *schema.Resource {
	return newAPI725Datasource("/interface/ethernet/poe/monitor", true)
}
