package routeros

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const testLoidPassword, testPloamPassword = "loid-hidden", "ploamhiddn"

var onuBase = unsetConfig{"name": cty.StringVal("ether1")}

var onuValues = map[string]string{
	"equipment_id": "tf-acc", "hw_version": "1.0", "loid": "loid", "omcc_version": "v1.5-ext", "registration_id": "0123456789",
	"serial_number": "MTIK1234", "sw_version": "2.0", "vendor_id": "MTIK",
}

func forEachOnuTransport(t *testing.T, test func(t *testing.T, core *unsetCore, base unsetConfig)) {
	forEachUnsetTransport(t, "routeros_interface_ethernet_pon", func(t *testing.T, core *unsetCore) {
		core.router.rows["*1"] = MikrotikItem{".id": "*1", "name": "ether1", "default-name": "ether1"}
		test(t, core, maps.Clone(onuBase))
	})
}

func withText(base unsetConfig, values map[string]string) unsetConfig {
	config := maps.Clone(base)
	for name, value := range values {
		config[name] = cty.StringVal(value)
	}
	return config
}

// neverPrinted is what RouterOS 7.26rc4 without a PON module does with these properties of /interface/ethernet: it accepts them,
// but does not print them.
func neverPrinted(router *unsetRouter) func() []MikrotikItem {
	var sent []MikrotikItem
	router.hook = func(command string, args map[string]string) (string, bool) {
		if command != "set" {
			return "", false
		}
		sent = append(sent, maps.Clone(args))
		for name := range args {
			if onuSchema()[KebabToSnake(strings.TrimPrefix(name, "!"))] != nil {
				delete(args, name)
			}
		}
		return "", false
	}
	return func() []MikrotikItem {
		router.mu.Lock()
		defer router.mu.Unlock()
		return slices.Clone(sent)
	}
}

func TestOnuInputs(t *testing.T) {
	for _, printed := range []bool{true, false} {
		t.Run(fmt.Sprintf("printed=%v", printed), func(t *testing.T) {
			forEachOnuTransport(t, func(t *testing.T, core *unsetCore, base unsetConfig) {
				sent := func() []MikrotikItem { return core.router.sets }
				if !printed {
					sent = neverPrinted(core.router)
				}
				last := func() MikrotikItem { return sent()[len(sent())-1] }

				config := withText(base, onuValues)
				core.apply(config)
				for name, value := range onuValues {
					if got := last()[SnakeToKebab(name)]; got != value {
						t.Errorf("the router got %s=%q, want %q", name, got, value)
					}
				}
				core.wantNoChange(config)

				config["serial_number"] = cty.StringVal("MTIK5678")
				core.apply(config)
				if got := last()["serial-number"]; got != "MTIK5678" {
					t.Errorf("the update sent serial-number=%q", got)
				}
				core.wantNoChange(config)

				core.apply(base)
				for name := range onuValues {
					wire := SnakeToKebab(name)
					_, unset := last()["!"+wire]
					if value, ok := last()[wire]; ok || !unset {
						t.Errorf("the removal sent %s=%q, unset %v", wire, value, unset)
					}
				}
				core.wantNoChange(base)
			})
		})
	}
}

// A PON module can have values of its own. They are no change, and an unrelated update does not send them back.
func TestOnuValuesOfTheRouter(t *testing.T) {
	forEachOnuTransport(t, func(t *testing.T, core *unsetCore, base unsetConfig) {
		core.apply(base)
		core.router.hand(MikrotikItem{"serial-number": "MTIK1234", "vendor-id": "MTIK", "registration-id": "x",
			"loid-password": testLoidPassword, "ploam-password": testPloamPassword, "disabled": "true"})
		core.wantNoChange(base)

		config := withText(base, map[string]string{"loid": "loid"})
		core.apply(config)
		args, unset := core.router.lastSet(t)
		for _, wire := range []string{"serial-number", "vendor-id", "registration-id", "loid-password", "ploam-password"} {
			if _, ok := args[wire]; ok || len(unset) != 0 {
				t.Errorf("an unrelated update sent %s, unset %v", wire, unset)
			}
		}
		if _, ok := args["disabled"]; ok {
			t.Error("an unrelated update sent disabled")
		}
		if packed := core.pack(core.state).MsgPack; bytes.Contains(packed, []byte(testLoidPassword)) || bytes.Contains(packed, []byte(testPloamPassword)) {
			t.Error("the state has a password that the router printed")
		}
	})
}

func TestOnuPasswords(t *testing.T) {
	forEachOnuTransport(t, func(t *testing.T, core *unsetCore, base unsetConfig) {
		logs := logRequests(t, core.server.provider.Meta().(Client))
		secrets := func(loid, ploam string, version int64) unsetConfig {
			config := maps.Clone(base)
			for name, value := range map[string]string{"loid_password": loid, "ploam_password": ploam} {
				if value != "" {
					config[name] = cty.StringVal(value)
				}
				if version != 0 {
					config[name+"_wo_version"] = cty.NumberIntVal(version)
				}
			}
			return config
		}
		wantSent := func(loid, ploam string) {
			t.Helper()
			if args, _ := core.router.lastSet(t); args["loid-password"] != loid || args["ploam-password"] != ploam {
				t.Errorf("the router got %v", args)
			}
		}
		hidden := func(what, text string) {
			t.Helper()
			for _, secret := range []string{testLoidPassword, testPloamPassword, "other-loid", "otherploam"} {
				if strings.Contains(text, secret) {
					t.Errorf("%s has the password %q", what, secret)
				}
			}
		}

		first := secrets(testLoidPassword, testPloamPassword, 1)
		planned, private := core.plan(first)
		hidden("the plan", string(core.pack(planned).MsgPack)+string(private))
		core.apply(first)
		wantSent(testLoidPassword, testPloamPassword)
		core.wantNoChange(first)
		core.wantNoChange(secrets("other-loid", "otherploam", 1)) // a write-only value alone is no change

		core.apply(secrets("other-loid", "otherploam", 2))
		wantSent("other-loid", "otherploam")
		hidden("the state", string(core.pack(core.state).MsgPack)+string(core.private))

		core.router.mu.Lock()
		core.router.hook = func(command string, args map[string]string) (string, bool) {
			return "failure: bad passwords " + args["loid-password"] + " and " + args["ploam-password"], command == "set"
		}
		core.router.mu.Unlock()
		_, err := core.tryApply(secrets(testLoidPassword, testPloamPassword, 3))
		if err == nil || !strings.Contains(err.Error(), "bad passwords *** and ***") {
			t.Errorf("the error is %v", err)
		} else {
			hidden("the error", err.Error())
		}
		hidden("the state after an error", string(core.pack(core.state).MsgPack)+string(core.private))
		core.router.mu.Lock()
		core.router.hook = nil
		core.router.mu.Unlock()

		core.apply(secrets("", "", 4))
		core.wantUnset("loid-password", "ploam-password")
		core.wantNoChange(secrets("", "", 4))

		if logs.Len() == 0 {
			t.Fatal("nothing was logged")
		}
		hidden("the log", logs.String())
	})
}

func TestOnuValidation(t *testing.T) {
	s := onuSchema()
	for name, tc := range map[string]struct{ good, bad []string }{
		"equipment_id":    {[]string{"", "a", strings.Repeat("a", 20)}, []string{strings.Repeat("a", 21)}},
		"hw_version":      {[]string{"", strings.Repeat("a", 14)}, []string{strings.Repeat("a", 15)}},
		"loid":            {[]string{"", strings.Repeat("a", 24)}, []string{strings.Repeat("a", 25)}},
		"loid_password":   {[]string{"", strings.Repeat("a", 12)}, []string{"hidden-hidden"}},
		"omcc_version":    {[]string{"", "v1.0", "v1.6", "v1.5-ext"}, []string{"1.0", "v1.6-ext"}},
		"ploam_password":  {[]string{"", "0123456789"}, []string{"hidden-hidden", "hidden"}},
		"registration_id": {[]string{"", strings.Repeat("a", 36)}, []string{"hidden" + strings.Repeat("a", 36)}},
		"serial_number":   {[]string{"", "MTIK1234"}, []string{"MTIK123", "MTIK12345678"}},
		"sw_version":      {[]string{"", strings.Repeat("a", 14)}, []string{strings.Repeat("a", 15)}},
		"vendor_id":       {[]string{"", "MTIK"}, []string{"MTI", "MTIKX"}},
	} {
		for _, value := range tc.good {
			if _, errs := s[name].ValidateFunc(value, name); len(errs) != 0 {
				t.Errorf("%s = %q: %v", name, value, errs)
			}
		}
		for _, value := range tc.bad {
			_, errs := s[name].ValidateFunc(value, name)
			if len(errs) == 0 {
				t.Errorf("%s = %q is accepted", name, value)
			}
			if strings.Contains(fmt.Sprint(errs), "hidden") {
				t.Errorf("the error of %s has the value: %v", name, errs)
			}
		}
	}
}

func TestOnuPasswordNeedsAVersion(t *testing.T) {
	forEachOnuTransport(t, func(t *testing.T, core *unsetCore, base unsetConfig) {
		resp, err := core.server.ValidateResourceConfig(context.Background(), &tfprotov6.ValidateResourceConfigRequest{
			TypeName: core.typeName, Config: core.pack(core.object(withText(base, map[string]string{"loid_password": testLoidPassword}))),
			ClientCapabilities: &tfprotov6.ValidateResourceConfigClientCapabilities{WriteOnlyAttributesAllowed: true}})
		if err != nil {
			t.Fatal(err)
		}
		if err := unsetErrors(resp.Diagnostics); err == nil || strings.Contains(err.Error(), testLoidPassword) {
			t.Errorf("the error is %v", err)
		}
	})
}

func TestOnuNeeds726(t *testing.T) {
	const typeName = "routeros_interface_ethernet_pon"
	core := newUnsetCore(t, "REST", typeName, &unsetRouter{})
	inputs := map[string]cty.Value{KeyDisabled: cty.False}
	for name := range onuSchema() {
		inputs[name] = cty.StringVal("")
		if strings.HasSuffix(name, writeOnlyVersionSuffix) {
			inputs[name] = cty.NumberIntVal(1)
		}
	}
	plan := func(version string, config unsetConfig) error {
		core.server.provider.SetMeta(&RestClient{Version: version, Transport: TransportREST})
		resp, err := core.server.PlanResourceChange(context.Background(), core.planRequest(config))
		if err != nil {
			t.Fatal(err)
		}
		return unsetErrors(resp.Diagnostics)
	}
	if err := plan("7.25.3", onuBase); err != nil {
		t.Errorf("%s without the new arguments: %v", typeName, err)
	}
	for name, value := range inputs {
		config := maps.Clone(onuBase)
		config[name] = value
		if err := plan("7.25.3", config); err == nil || !strings.Contains(err.Error(), name+" requires RouterOS 7.26 or later") {
			t.Errorf("%s.%s on 7.25.3: %v", typeName, name, err)
		}
		if err := plan("7.26", config); err != nil {
			t.Errorf("%s.%s on 7.26: %v", typeName, name, err)
		}
	}
}

// RouterOS 7.25 refuses the properties, also in an unset. The state can have them after a downgrade.
func TestOnuInputsAfterADowngrade(t *testing.T) {
	forEachOnuTransport(t, func(t *testing.T, core *unsetCore, base unsetConfig) {
		config := withText(base, onuValues)
		config["loid_password"], config["loid_password_wo_version"] = cty.StringVal(testLoidPassword), cty.NumberIntVal(1)
		core.apply(config)

		core.router.mu.Lock()
		for name := range onuSchema() {
			delete(core.router.rows["*1"], SnakeToKebab(name))
		}
		core.router.hook = func(_ string, args map[string]string) (string, bool) {
			for name := range args {
				if onuSchema()[KebabToSnake(strings.TrimPrefix(name, "!"))] != nil {
					return "unknown parameter " + name, true
				}
			}
			return "", false
		}
		core.router.mu.Unlock()
		core.server.provider.SetMeta(oldRouter{core.server.provider.Meta().(Client)})

		core.apply(base)
		core.wantNoChange(base)
	})
}

// No router of the tests has a PON module, so its menu has no entry and only the plan can be tried. What the resource sends is
// tested without a router above.
func TestAccEthernetOnuOn725(t *testing.T) {
	if !strings.HasPrefix(os.Getenv("ROS_VERSION"), "7.25") {
		t.Skip("needs a RouterOS 7.25 router")
	}
	testAccResetCase(t, func(string) []resource.TestStep {
		return []resource.TestStep{{
			Config: providerConfig + `
resource "routeros_interface_ethernet_pon" "test" {
  name          = "ether3"
  serial_number = "MTIK1234"
}
`,
			PlanOnly:    true,
			ExpectError: regexp.MustCompile(`serial_number\s+requires\s+RouterOS\s+7\.26`),
		}}
	}, nil)
}

// The state can have these from RouterOS 7.25. RouterOS 7.26 refuses them.
func TestPonStatusOfTheRouterIsNotSent(t *testing.T) {
	forEachOnuTransport(t, func(t *testing.T, core *unsetCore, base unsetConfig) {
		core.router.hand(MikrotikItem{"status": "up", "olt-max-mtu": "1500"})
		core.apply(base)
		core.wantText("status", "up")
		if value := generatedAttributes(ResourceInterfaceEthernetPon().Schema, core.state.AsValueMap())["status"]; !value.IsNull() {
			t.Errorf("the generated configuration has status = %#v", value)
		}
		core.router.refuses("set", "status", "olt-max-mtu")
		core.apply(withText(base, map[string]string{"vendor_id": "MTIK"}))
		if got := core.router.row()["vendor-id"]; got != "MTIK" {
			t.Errorf("the router has vendor-id=%q", got)
		}

		// A configured one still goes to the router, so nobody takes it for applied.
		config := withText(base, map[string]string{"vendor_id": "MTIK", "status": "down"})
		if _, err := core.tryApply(config); err == nil || !strings.Contains(err.Error(), "unknown parameter status") {
			t.Errorf("error %v", err)
		}
	})
}

// A refused value must not stay in the state: a read keeps it, because RouterOS 7.26 does not print it, and the next plan is empty.
func TestPonStatusIsRefusedAgain(t *testing.T) {
	for name, value := range map[string]cty.Value{"status": cty.StringVal("up"), "olt_max_mtu": cty.NumberIntVal(1500)} {
		t.Run(name, func(t *testing.T) {
			forEachOnuTransport(t, func(t *testing.T, core *unsetCore, base unsetConfig) {
				a := replacedArgument{name: name, wire: SnakeToKebab(name), base: base}
				core.apply(base)
				a.refuse(core.router)
				a.wantRefusedTwice(core, a.with(unsetConfig{name: value}))
				core.wantNoChange(base)
			})
		})
	}
}
