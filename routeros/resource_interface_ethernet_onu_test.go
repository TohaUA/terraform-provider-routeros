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
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const testLoidPassword, testPloamPassword = "loid-hidden", "ploamhiddn"

var onuResources = map[string]unsetConfig{
	"routeros_interface_ethernet":     {"factory_name": cty.StringVal("ether1"), "name": cty.StringVal("ether1")},
	"routeros_interface_ethernet_pon": {"name": cty.StringVal("ether1")},
}

var onuValues = map[string]string{
	"equipment_id": "tf-acc", "hw_version": "1.0", "loid": "loid", "omcc_version": "v1.5-ext", "registration_id": "0123456789",
	"serial_number": "MTIK1234", "sw_version": "2.0", "vendor_id": "MTIK",
}

func forEachOnuResource(t *testing.T, test func(t *testing.T, core *unsetCore, base unsetConfig)) {
	for typeName, base := range onuResources {
		t.Run(typeName, func(t *testing.T) {
			forEachUnsetTransport(t, typeName, func(t *testing.T, core *unsetCore) {
				core.router.rows["*1"] = MikrotikItem{".id": "*1", "name": "ether1", "default-name": "ether1"}
				test(t, core, base)
			})
		})
	}
}

func withText(base unsetConfig, values map[string]string) unsetConfig {
	config := maps.Clone(base)
	for name, value := range values {
		config[name] = cty.StringVal(value)
	}
	return config
}

// neverPrinted is RouterOS 7.26rc4 without a PON module: it accepts the properties, but does not print them.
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
			forEachOnuResource(t, func(t *testing.T, core *unsetCore, base unsetConfig) {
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
	forEachOnuResource(t, func(t *testing.T, core *unsetCore, base unsetConfig) {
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
		if _, ok := args["disabled"]; ok && core.typeName == "routeros_interface_ethernet_pon" {
			t.Error("an unrelated update sent disabled")
		}
		if packed := core.pack(core.state).MsgPack; bytes.Contains(packed, []byte(testLoidPassword)) || bytes.Contains(packed, []byte(testPloamPassword)) {
			t.Error("the state has a password that the router printed")
		}
	})
}

func TestOnuPasswords(t *testing.T) {
	forEachOnuResource(t, func(t *testing.T, core *unsetCore, base unsetConfig) {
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
	forEachOnuResource(t, func(t *testing.T, core *unsetCore, base unsetConfig) {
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
	for typeName, base := range onuResources {
		core := newUnsetCore(t, "REST", typeName, &unsetRouter{})
		inputs := map[string]cty.Value{}
		for name := range onuSchema() {
			inputs[name] = cty.StringVal("")
			if strings.HasSuffix(name, writeOnlyVersionSuffix) {
				inputs[name] = cty.NumberIntVal(1)
			}
		}
		if typeName == "routeros_interface_ethernet_pon" {
			inputs[KeyDisabled] = cty.False
		}
		plan := func(version string, config unsetConfig) error {
			core.server.provider.SetMeta(&RestClient{Version: version, Transport: TransportREST})
			resp, err := core.server.PlanResourceChange(context.Background(), core.planRequest(config))
			if err != nil {
				t.Fatal(err)
			}
			return unsetErrors(resp.Diagnostics)
		}
		if err := plan("7.25.3", base); err != nil {
			t.Errorf("%s without the new arguments: %v", typeName, err)
		}
		for name, value := range inputs {
			config := maps.Clone(base)
			config[name] = value
			if err := plan("7.25.3", config); err == nil || !strings.Contains(err.Error(), name+" requires RouterOS 7.26 or later") {
				t.Errorf("%s.%s on 7.25.3: %v", typeName, name, err)
			}
			if err := plan("7.26", config); err != nil {
				t.Errorf("%s.%s on 7.26: %v", typeName, name, err)
			}
		}
	}
}

// RouterOS 7.25 refuses the properties, also in an unset. The state can have them after a downgrade.
func TestOnuInputsAfterADowngrade(t *testing.T) {
	forEachOnuResource(t, func(t *testing.T, core *unsetCore, base unsetConfig) {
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

// The virtual router accepts the properties, but has no PON module that uses them, and does not print them. So this proves
// only that the requests are right.
func TestAccRouterOS726EthernetOnu(t *testing.T) {
	testAccRequire726(t)
	const name = "routeros_interface_ethernet.test"
	config := func(arguments string) string {
		return providerConfig + "resource \"routeros_interface_ethernet\" \"test\" {\n  factory_name = \"ether3\"\n  name = \"ether3\"\n" + arguments + "}\n"
	}
	step := func(arguments string, action plancheck.ResourceActionType) resource.TestStep {
		return resource.TestStep{
			Config: config(arguments),
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, action)},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
			Check: func(s *terraform.State) error {
				for attribute, value := range s.RootModule().Resources[name].Primary.Attributes {
					if value == testLoidPassword || value == testPloamPassword {
						return fmt.Errorf("the state has the password in %s", attribute)
					}
				}
				return nil
			},
		}
	}
	const onu = `
  equipment_id    = "tf-acc"
  hw_version      = "1.0"
  loid            = "loid"
  omcc_version    = "v1.5-ext"
  registration_id = "0123456789"
  serial_number   = "MTIK1234"
  sw_version      = "2.0"
  vendor_id       = "MTIK"
`
	passwords := func(version int) string {
		return fmt.Sprintf("  loid_password = %q\n  loid_password_wo_version = %d\n  ploam_password = %q\n  ploam_password_wo_version = %d\n",
			testLoidPassword, version, testPloamPassword, version)
	}
	testAccResetCase(t, func(string) []resource.TestStep {
		return []resource.TestStep{
			{ // not the last step: the destroy uses the last configuration
				Config:      config("  serial_number = \"MTIK12345678\"\n"),
				ExpectError: regexp.MustCompile(`expected\s+length\s+of\s+serial_number`),
			},
			step(onu+passwords(1), plancheck.ResourceActionCreate),
			step(strings.Replace(onu, "MTIK1234", "MTIK5678", 1)+passwords(2), plancheck.ResourceActionUpdate),
			step("  loid_password_wo_version = 3\n  ploam_password_wo_version = 3\n", plancheck.ResourceActionUpdate),
			step("", plancheck.ResourceActionUpdate),
		}
	}, nil)
}

func TestAccEthernetOnuOn725(t *testing.T) {
	if !strings.HasPrefix(os.Getenv("ROS_VERSION"), "7.25") {
		t.Skip("needs a RouterOS 7.25 router")
	}
	config := func(argument string) string {
		return providerConfig + "resource \"routeros_interface_ethernet\" \"test\" {\n  factory_name = \"ether3\"\n  name = \"ether3\"\n" + argument + "}\n"
	}
	testAccResetCase(t, func(string) []resource.TestStep {
		return []resource.TestStep{
			{Config: config("  serial_number = \"MTIK1234\"\n"), PlanOnly: true, ExpectError: regexp.MustCompile(`serial_number\s+requires\s+RouterOS\s+7\.26`)},
			{Config: config(""), ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
		}
	}, nil)
}
