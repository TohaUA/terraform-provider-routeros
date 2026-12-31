package routeros

import "github.com/terraform-routeros/terraform-provider-routeros/internal/schema"

// https://manual.mikrotik.com/docs/7.25/cli-reference/caps-man/actual-interface-configuration/
func DatasourceCapsManActualInterfaceConfiguration() *schema.Resource {
	return newAPI725Datasource("/caps-man/actual-interface-configuration", false)
}
