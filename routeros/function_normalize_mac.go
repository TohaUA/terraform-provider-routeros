package routeros

import (
	"context"
	"encoding/hex"
	"net"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/function"
)

type normalizeMACFunction struct{}

func newNormalizeMACFunction() function.Function { return normalizeMACFunction{} }

func (normalizeMACFunction) Metadata(_ context.Context, _ function.MetadataRequest, resp *function.MetadataResponse) {
	resp.Name = "normalize_mac"
}

func (normalizeMACFunction) Definition(_ context.Context, _ function.DefinitionRequest, resp *function.DefinitionResponse) {
	resp.Definition = function.Definition{
		Summary: "Convert a MAC address to the RouterOS notation",
		MarkdownDescription: "Converts a 48-bit MAC address to the notation RouterOS prints: upper case, separated by " +
			"colons.\n\n" +
			"The function accepts `aa:bb:cc:dd:ee:ff`, `aa-bb-cc-dd-ee-ff`, `aabb.ccdd.eeff` and `aabbccddeeff`, in " +
			"upper or lower case. Anything else is an error, including a blank value, surrounding whitespace, and the " +
			"`!` or `/mask` that some RouterOS matchers accept.",
		Parameters: []function.Parameter{
			function.StringParameter{
				Name:                "mac",
				MarkdownDescription: "MAC address, for example `aabb.ccdd.eeff`.",
			},
		},
		Return: function.StringReturn{},
	}
}

func (normalizeMACFunction) Run(ctx context.Context, req function.RunRequest, resp *function.RunResponse) {
	var mac string
	if resp.Error = req.Arguments.Get(ctx, &mac); resp.Error != nil {
		return
	}

	if strings.TrimSpace(mac) == "" {
		resp.Error = function.NewArgumentFuncError(0, "the MAC address must not be blank")
		return
	}

	normalized := normalizeMAC(mac)
	if normalized == "" {
		// The value stays out of the error, because Terraform prints it even when the argument is sensitive.
		resp.Error = function.NewArgumentFuncError(0, "the value is not a 48-bit MAC address such as "+
			"AA:BB:CC:DD:EE:FF, AA-BB-CC-DD-EE-FF, AABB.CCDD.EEFF or AABBCCDDEEFF")
		return
	}

	resp.Error = resp.Result.Set(ctx, normalized)
}

// normalizeMAC returns an empty string for anything but a 48-bit MAC address.
func normalizeMAC(mac string) string {
	// net.ParseMAC knows every notation but the one without separators. It also accepts longer addresses.
	address, err := net.ParseMAC(mac)
	if err != nil {
		address, err = hex.DecodeString(mac)
	}
	if err != nil || len(address) != 6 {
		return ""
	}

	return strings.ToUpper(address.String())
}
