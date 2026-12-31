package routeros

import "github.com/terraform-routeros/terraform-provider-routeros/internal/schema"

// https://manual.mikrotik.com/docs/7.25/cli-reference/ip/cloud/back-to-home-file/settings/remove-certificate/
func ResourceIpCloudBackToHomeRemoveCertificate() *schema.Resource {
	return newAPI725Action("/ip/cloud/back-to-home-file/settings/remove-certificate")
}
