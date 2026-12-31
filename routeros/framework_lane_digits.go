package routeros

// These have an attribute that begins with a digit, see internal/fwadapter/digits.go.
var frameworkLaneDigits = servedNames{
	resources: []string{
		"routeros_ipv6_nd_prefix",
		"routeros_wifi_interworking",
	},
}
