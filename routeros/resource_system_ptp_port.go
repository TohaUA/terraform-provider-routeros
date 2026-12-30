package routeros

import "github.com/terraform-routeros/terraform-provider-routeros/internal/schema"

// ResourceSystemPtpPort manages /system/ptp/port on RouterOS 7.25.1+.
// https://manual.mikrotik.com/docs/7.25/cli-reference/system/ptp/port/
func ResourceSystemPtpPort() *schema.Resource {
	return newAPI725Resource("/system/ptp/port", "list")
}
