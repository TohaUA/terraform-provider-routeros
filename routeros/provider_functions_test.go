package routeros

import (
	"context"
	"math"
	"math/big"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

// testCallFunction calls a function the way Terraform does: through the mux, on a provider that was never configured.
func testCallFunction(t *testing.T, name string, argType, returnType tftypes.Type, arg any) (tftypes.Value, *tfprotov6.FunctionError) {
	t.Helper()
	testClearProviderEnv(t)

	value, err := tfprotov6.NewDynamicValue(argType, tftypes.NewValue(argType, arg))
	if err != nil {
		t.Fatalf("failed to encode the argument: %v", err)
	}

	resp, err := testMuxServer(t, NewProvider()).CallFunction(context.Background(),
		&tfprotov6.CallFunctionRequest{Name: name, Arguments: []*tfprotov6.DynamicValue{&value}})
	if err != nil {
		t.Fatalf("CallFunction() failed: %v", err)
	}
	if resp.Error != nil {
		return tftypes.Value{}, resp.Error
	}

	result, err := resp.Result.Unmarshal(returnType)
	if err != nil {
		t.Fatalf("failed to decode the result: %v", err)
	}

	return result, nil
}

// testArgumentError checks that the error points at the argument and names the problem. The argument can be sensitive,
// so the error must not repeat it.
func testArgumentError(t *testing.T, got *tfprotov6.FunctionError, want, arg string) {
	t.Helper()

	if got == nil {
		t.Fatalf("got no error, want one containing %q", want)
	}
	if got.FunctionArgument == nil || *got.FunctionArgument != 0 {
		t.Errorf("error is not bound to the first argument: %+v", got)
	}
	if !strings.Contains(got.Text, want) {
		t.Errorf("error = %q, want it to contain %q", got.Text, want)
	}
	if strings.TrimSpace(arg) != "" && strings.Contains(got.Text, arg) {
		t.Errorf("error %q repeats the argument", got.Text)
	}
}

// testNumber parses a number with the precision Terraform uses for a number in the configuration.
func testNumber(t *testing.T, s string) *big.Float {
	t.Helper()

	n, _, err := big.ParseFloat(s, 10, 512, big.ToNearestEven)
	if err != nil {
		t.Fatalf("bad number %q: %v", s, err)
	}

	return n
}

func testParseDuration(t *testing.T, s string) (*big.Float, *tfprotov6.FunctionError) {
	t.Helper()

	result, funcErr := testCallFunction(t, "parse_duration", tftypes.String, tftypes.Number, s)
	if funcErr != nil {
		return nil, funcErr
	}
	var n big.Float
	if err := result.As(&n); err != nil {
		t.Fatal(err)
	}

	return &n, nil
}

func testFormatDuration(t *testing.T, n *big.Float) (string, *tfprotov6.FunctionError) {
	t.Helper()

	result, funcErr := testCallFunction(t, "format_duration", tftypes.Number, tftypes.String, n)
	if funcErr != nil {
		return "", funcErr
	}
	var s string
	if err := result.As(&s); err != nil {
		t.Fatal(err)
	}

	return s, nil
}

// The canonical column is what format_duration makes of the result, so every case is also a round trip.
func TestFunctionParseDuration(t *testing.T) {
	for _, tc := range []struct{ in, want, canonical string }{
		{"1d2h3m4s", "93784", "1d2h3m4s"},
		{"0s", "0", "0s"},
		{"0", "0", "0s"},
		{"00:00:00", "0", "0s"},
		// Weeks, and values that overflow into the next unit.
		{"1w", "604800", "1w"},
		{"163w4d9h", "98960400", "163w4d9h"},
		{"27489h", "98960400", "163w4d9h"},
		{"90m", "5400", "1h30m"},
		// Below one second. ParseDuration reads "us" as nanoseconds; this function must not.
		{"1us", "0.000001", "1us"},
		{"1000us", "0.001", "1ms"},
		{"100ms", "0.1", "100ms"},
		{"1s150ms", "1.15", "1s150ms"},
		{"1m1ms1us", "60.001001", "1m1ms1us"},
		// Fractions.
		{"1.5h", "5400", "1h30m"},
		{"0.12", "0.12", "120ms"},
		{"0.5ms", "0.0005", "500us"},
		// No unit means seconds.
		{"300", "300", "5m"},
		// Clock form.
		{"00:00:10", "10", "10s"},
		{"00:00:10.5", "10.5", "10s500ms"},
		{"36:00:00", "129600", "1d12h"},
		{"1d 00:00:00", "86400", "1d"},
		{"1d00:00:01", "86401", "1d1s"},
		{"2w 1d 03:04:05", "1307045", "2w1d3h4m5s"},
		{"1w2d 3h", "788400", "1w2d3h"},
		// The upper limit.
		{"4294967295", "4294967295", "7101w3d6h28m15s"},
	} {
		t.Run(tc.in, func(t *testing.T) {
			got, funcErr := testParseDuration(t, tc.in)
			if funcErr != nil {
				t.Fatalf("parse_duration returned an error: %s", funcErr.Text)
			}
			if want := testNumber(t, tc.want); got.Cmp(want) != 0 {
				t.Errorf("parse_duration = %s, want %s", got.Text('g', 30), tc.want)
			}

			canonical, funcErr := testFormatDuration(t, got)
			if funcErr != nil {
				t.Fatalf("format_duration returned an error: %s", funcErr.Text)
			}
			if canonical != tc.canonical {
				t.Errorf("format_duration = %q, want %q", canonical, tc.canonical)
			}

			again, funcErr := testParseDuration(t, canonical)
			if funcErr != nil || again.Cmp(got) != 0 {
				t.Errorf("parse_duration(%q) = %v, %v, want %v", canonical, again, funcErr, got)
			}
		})
	}
}

func TestFunctionParseDurationErrors(t *testing.T) {
	const malformed = "not a RouterOS duration"

	for _, tc := range []struct{ in, want string }{
		{"", "blank"},
		{" \t", "blank"},
		{" 5s", "whitespace"},
		{"5s\n", "whitespace"},
		{"-5s", "negative"},
		{"-00:00:01", "negative"},
		{"infinity", malformed},
		{"none", malformed},
		{"5S", malformed},
		{"1ns", malformed},
		{"1y", malformed},
		{"1e3", malformed},
		{"+5s", malformed},
		{"1.s", malformed},
		{".5s", malformed},
		{"1,5s", malformed},
		{"1s2m", malformed},
		{"1h1h", malformed},
		// Half a duration: ParseDuration drops the day from "0 1d".
		{"0 1d", malformed},
		{"3d 0", malformed},
		{"1h30", malformed},
		{"01:30", malformed},
		{"00:60:00", malformed},
		{"00:00:60", malformed},
		{"1h 00:00:01", malformed},
		{"4294967296", "4294967295"},
		{"7102w", "4294967295"},
		{strings.Repeat("9", 400) + "w", "4294967295"},
		{"0.5us", "microsecond"},
		{"0.0000001", "microsecond"},
	} {
		t.Run(tc.in, func(t *testing.T) {
			_, funcErr := testParseDuration(t, tc.in)
			testArgumentError(t, funcErr, tc.want, tc.in)
		})
	}
}

func TestFunctionFormatDuration(t *testing.T) {
	sum := new(big.Float).SetPrec(512).Add(testNumber(t, "0.1"), testNumber(t, "0.2"))
	remainder := new(big.Float).SetPrec(512).Sub(testNumber(t, "0.3"), testNumber(t, "0.1"))
	remainder.Sub(remainder, testNumber(t, "0.2"))
	if remainder.Sign() == 0 {
		t.Fatal("0.3 - 0.1 - 0.2 leaves no remainder, so it does not test anything")
	}
	tripled := new(big.Float).SetPrec(512).Mul(big.NewFloat(86400.1), testNumber(t, "3"))
	added := new(big.Float).SetPrec(512).Add(big.NewFloat(86400.1), testNumber(t, "0.1"))

	for name, tc := range map[string]struct {
		in   *big.Float
		want string
	}{
		"calculated in Terraform":     {sum, "300ms"},
		"just below a microsecond":    {testNumber(t, "0.29999999999999999"), "300ms"},
		"calculated zero":             {remainder, "0s"},
		"calculated zero, negated":    {new(big.Float).Neg(remainder), "0s"},
		"from a float64":              {big.NewFloat(0.1), "100ms"},
		"from a float64, below 0.3":   {big.NewFloat(0.3), "300ms"},
		"from a float64, over a day":  {big.NewFloat(86400.1), "1d100ms"},
		"from a float64, upper limit": {big.NewFloat(4294967294.000001), "7101w3d6h28m14s1us"},
		"every unit":                  {testNumber(t, "694861.001001"), "1w1d1h1m1s1ms1us"},
		// pow(86400.1, 1) * 3 in Terraform: the result keeps the rounding error of the float64, but is not one itself.
		"float64, multiplied":     {tripled, "3d300ms"},
		"float64, added to":       {added, "1d200ms"},
		"float64, 100 days added": {new(big.Float).SetPrec(512).Add(big.NewFloat(8640000.1), testNumber(t, "0.1")), "14w2d200ms"},
	} {
		t.Run(name, func(t *testing.T) {
			got, funcErr := testFormatDuration(t, tc.in)
			if funcErr != nil {
				t.Fatalf("format_duration returned an error: %s", funcErr.Text)
			}
			if got != tc.want {
				t.Errorf("format_duration = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFunctionFormatDurationErrors(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"-1", "negative"},
		{"-0.0000001", "negative"},
		{"4294967295.000001", "4294967295"},
		{"1e1000", "4294967295"},
		{"0.0000015", "microsecond"},
		{"1e-11", "microsecond"},
		{"-1e-11", "negative"},
		{"86400.1000001", "microsecond"},
		{"4294967294.0000001", "microsecond"},
	} {
		t.Run(tc.in, func(t *testing.T) {
			_, funcErr := testFormatDuration(t, testNumber(t, tc.in))
			testArgumentError(t, funcErr, tc.want, tc.in)
		})
	}

	for _, sign := range []int{-1, 1} {
		if got, err := formatDuration(big.NewFloat(math.Inf(sign))); err == nil {
			t.Errorf("formatDuration(infinity) = %q, want an error", got)
		}
	}
}

func TestFunctionNormalizeMAC(t *testing.T) {
	const want = "AA:BB:CC:0D:EE:FF"

	for _, in := range []string{
		want, "aa:bb:cc:0d:ee:ff", "Aa-bB-cc-0D-ee-FF", "aabb.cc0d.eeff", "AABBCC0DEEFF", "aabbcc0deeff",
	} {
		t.Run(in, func(t *testing.T) {
			result, funcErr := testCallFunction(t, "normalize_mac", tftypes.String, tftypes.String, in)
			if funcErr != nil {
				t.Fatalf("normalize_mac returned an error: %s", funcErr.Text)
			}
			if !result.Equal(tftypes.NewValue(tftypes.String, want)) {
				t.Errorf("normalize_mac = %s, want %q", result, want)
			}
		})
	}
}

func TestFunctionNormalizeMACErrors(t *testing.T) {
	const malformed = "not a 48-bit MAC address"

	for _, tc := range []struct{ in, want string }{
		{"", "blank"},
		{"  ", "blank"},
		{" A1:B2:CC:DD:EE:FF", malformed},
		{"A1:B2:CC:DD:EE", malformed},
		{"A1:B2:CC:DD:EE:GG", malformed},
		{"A1B2CCDDEEGG", malformed},
		{"A1B2CCDDEEF", malformed},
		{"A:B:C:D:E:F", malformed},
		{"A1:B2:CC-DD-EE-FF", malformed},
		{"A1B2:CCDD:EEFF", malformed},
		{"!A1:B2:CC:DD:EE:FF", malformed},
		{"A1:B2:CC:DD:EE:FF/FF:FF:FF:FF:FF:FF", malformed},
		// EUI-64, which net.ParseMAC accepts.
		{"02:00:5e:10:00:00:00:01", malformed},
	} {
		t.Run(tc.in, func(t *testing.T) {
			_, funcErr := testCallFunction(t, "normalize_mac", tftypes.String, tftypes.String, tc.in)
			testArgumentError(t, funcErr, tc.want, tc.in)
		})
	}
}

// Terraform rejects a null argument and answers an unknown one with an unknown result, without calling the provider, as
// long as the definition does not ask for them.
func TestFunctionDefinitions(t *testing.T) {
	testClearProviderEnv(t)

	for name, f := range testProviderSchema(t, testMuxServer(t, NewProvider())).Functions {
		if len(f.Parameters) != 1 || f.VariadicParameter != nil {
			t.Errorf("%s: parameters = %d, want 1", name, len(f.Parameters))
			continue
		}
		if p := f.Parameters[0]; p.AllowNullValue || p.AllowUnknownValues {
			t.Errorf("%s: allows null = %v, allows unknown = %v", name, p.AllowNullValue, p.AllowUnknownValues)
		}
	}
}

// Terraform itself handles sensitive, unknown and null arguments, so only a run of Terraform can show the result.
func TestAccProviderFunctions(t *testing.T) {
	checks := tfversion.SkipBelow(tfversion.Version1_8_0)

	resource.Test(t, resource.TestCase{
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{checks},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
output "parse"     { value = provider::routeros::parse_duration("1d 02:03:04") }
output "parse_us"  { value = provider::routeros::parse_duration("1us") == 0.000001 }
output "parse_ms"  { value = provider::routeros::parse_duration("100ms") == 0.1 }
output "format"    { value = provider::routeros::format_duration(93784) }
output "format_ms" { value = provider::routeros::format_duration(0.1 + 0.2) }
output "mac"       { value = provider::routeros::normalize_mac("aabb.ccdd.eeff") }

output "sensitive" {
  value = [
    issensitive(provider::routeros::parse_duration(sensitive("1d"))),
    issensitive(provider::routeros::format_duration(sensitive(60))),
    issensitive(provider::routeros::normalize_mac(sensitive("aabb.ccdd.eeff"))),
    issensitive(provider::routeros::parse_duration("1d")),
  ]
}
`,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownOutputValue("parse", knownvalue.Int64Exact(93784)),
					statecheck.ExpectKnownOutputValue("parse_us", knownvalue.Bool(true)),
					statecheck.ExpectKnownOutputValue("parse_ms", knownvalue.Bool(true)),
					statecheck.ExpectKnownOutputValue("format", knownvalue.StringExact("1d2h3m4s")),
					statecheck.ExpectKnownOutputValue("format_ms", knownvalue.StringExact("300ms")),
					statecheck.ExpectKnownOutputValue("mac", knownvalue.StringExact("AA:BB:CC:DD:EE:FF")),
					statecheck.ExpectKnownOutputValue("sensitive", knownvalue.TupleExact([]knownvalue.Check{
						knownvalue.Bool(true), knownvalue.Bool(true), knownvalue.Bool(true), knownvalue.Bool(false),
					})),
				},
			},
			{
				Config:      `output "test" { value = provider::routeros::parse_duration(sensitive("1d")) }`,
				ExpectError: regexp.MustCompile(`Output refers to sensitive values`),
			},
			{
				Config:      `output "test" { value = provider::routeros::parse_duration(null) }`,
				ExpectError: regexp.MustCompile(`argument must not be null`),
			},
			{
				Config:      `output "test" { value = provider::routeros::parse_duration("soon") }`,
				ExpectError: regexp.MustCompile(`(?s)Invalid value for "duration" parameter.*not a RouterOS\s+duration`),
			},
			{
				Config: `
resource "terraform_data" "test" { input = "aabb.ccdd.eeff" }

output "test" { value = provider::routeros::normalize_mac(terraform_data.test.output) }
`,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectUnknownOutputValue("test")},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownOutputValue("test", knownvalue.StringExact("AA:BB:CC:DD:EE:FF")),
				},
			},
		},
	})
}
