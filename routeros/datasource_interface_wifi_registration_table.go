package routeros

import "github.com/terraform-routeros/terraform-provider-routeros/internal/schema"

// https://manual.mikrotik.com/docs/7.25/cli-reference/interface/wifi/registration-table/
func DatasourceWifiRegistrationTable() *schema.Resource {
	return newAPI725Datasource("/interface/wifi/registration-table", false)
}
