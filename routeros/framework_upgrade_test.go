package routeros

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/config"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// releasedVersion is the last release before the move, whose state users have.
const releasedVersion = "2.24.0"

// upgradeCase is an existing configuration of a moved resource or data source. Set arguments to empty values too, such as
// `comment = ""`: they are where the libraries differ.
type upgradeCase struct {
	name   string // the resource or data source, which a lane has to serve with the Framework
	config string // without a provider block

	// jsonOverride is an override file for config: only the JSON syntax takes a name that begins with a digit.
	jsonOverride string

	// importID also checks a state that v2.24.0 has imported, for the resource address in importOf.
	importOf, importID string

	// change replaces a text of config or jsonOverride after the upgrade. The new code has to update the object of v2.24.0 then.
	// Every test ends with a destroy by the new code.
	change [2]string

	// importUpdates are the attributes that v2.24.0 itself updates in the first apply after its import. The new code still has
	// to plan nothing after that.
	importUpdates []string
}

// testUpgrades creates each object with the released provider from the Terraform Registry. Then the new code has to read this
// state and plan nothing, over the API and over REST.
func testUpgrades(t *testing.T, cases []upgradeCase) {
	t.Helper()
	testUpgradesFrom(t, releasedVersion, cases)
}

func testUpgradesFrom(t *testing.T, version string, cases []upgradeCase) {
	served := frameworkNames()
	released := map[string]resource.ExternalProvider{"routeros": {Source: "TohaUA/routeros", VersionConstraint: version}}
	for i, tc := range cases {
		if !inUpgradePart(t, os.Getenv("UPGRADE_PART"), i) {
			continue
		}
		if !slices.Contains(served.resources, tc.name) && !slices.Contains(served.dataSources, tc.name) {
			t.Errorf("%s is not in a lane, so this test would prove nothing", tc.name)
			continue
		}
		for _, transport := range testNames {
			t.Run(tc.name+"/"+transport, func(t *testing.T) {
				// The state names the provider that wrote it, so the new code has to have the same name.
				t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "tohaua")
				config := providerConfig + tc.config
				nothing := resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{noChange{}, plancheck.ExpectEmptyPlan()},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				}
				created := resource.TestStep{ExternalProviders: released, Config: config}
				upgraded := resource.TestStep{
					ProtoV6ProviderFactories: testAccProtoV6ProviderFactories, Config: config, ConfigPlanChecks: nothing,
				}
				// One test cannot go back to the released provider after the new code: Terraform has locked another one then.
				forgotten := false
				all := map[string][]resource.TestStep{"created": {created, upgraded}}
				if tc.change != [2]string{} {
					all["created"] = append(all["created"], resource.TestStep{
						ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
						Config:                   strings.Replace(config, tc.change[0], tc.change[1], 1),
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(addressIn(tc), plancheck.ResourceActionUpdate)},
							PostApplyPostRefresh: nothing.PostApplyPostRefresh,
						},
					})
				}
				if tc.importID != "" {
					all["imported"] = []resource.TestStep{
						created,
						{ExternalProviders: released, Config: providerConfig + forget(tc), PreConfig: func() { forgotten = true }},
						{
							ExternalProviders: released,
							Config:            importing(config, tc),
							ConfigPlanChecks:  resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{noChange{except: tc.importUpdates}}},
						},
						upgraded,
					}
				}
				// Always in this order: what one of them leaves on the router must not depend on chance.
				for _, name := range slices.Sorted(maps.Keys(all)) {
					steps := all[name]
					for i := range steps {
						override := tc.jsonOverride
						if name == "created" && i == 2 {
							override = strings.Replace(override, tc.change[0], tc.change[1], 1)
						}
						steps[i] = withOverride(t, steps[i], addressIn(tc), version, override)
					}
					t.Run(name, func(t *testing.T) {
						if name == "imported" {
							// Before the import only the router has the object. The new code imports it and destroys it. If the
							// import did work, the object is gone by now and this is one more error.
							t.Cleanup(func() {
								if t.Failed() && forgotten {
									resource.Test(t, resource.TestCase{Steps: []resource.TestStep{withOverride(t, resource.TestStep{
										ProtoV6ProviderFactories: testAccProtoV6ProviderFactories, Config: importing(config, tc),
									}, addressIn(tc), version, tc.jsonOverride)}})
								}
							})
						}
						resource.Test(t, resource.TestCase{
							PreCheck: func() {
								testAccPreCheck(t)
								testSetTransportEnv(t, transport)
							},
							Steps: steps,
						})
					})
				}
			})
		}
	}
}

// withOverride adds an override file to a step that has the resource. Such a step has a directory instead of a text, and there
// the released provider can only stand in the configuration itself.
func withOverride(t *testing.T, step resource.TestStep, address, version, override string) resource.TestStep {
	t.Helper()
	resourceType, name, _ := strings.Cut(address, ".")
	if override == "" || !strings.Contains(step.Config, fmt.Sprintf("resource %q %q", resourceType, name)) {
		return step
	}
	provider := `source = "tohaua/routeros"`
	if step.ExternalProviders != nil {
		provider += fmt.Sprintf("\n      version = %q", version)
	}
	dir := t.TempDir()
	for file, content := range map[string]string{
		"main.tf":               fmt.Sprintf("terraform {\n  required_providers {\n    routeros = {\n      %s\n    }\n  }\n}\n", provider) + step.Config,
		"main_override.tf.json": override,
	} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	step.Config, step.ExternalProviders, step.ConfigDirectory = "", nil, config.StaticDirectory(dir)
	return step
}

func importing(config string, tc upgradeCase) string {
	return config + fmt.Sprintf("\nimport {\n  to = %s\n  id = %q\n}\n", tc.importOf, tc.importID)
}

// inUpgradePart says that a CI job runs the case with this index. part is "upgrade 1/4", or anything else for all cases.
func inUpgradePart(t *testing.T, part string, index int) bool {
	t.Helper()
	share, ok := strings.CutPrefix(part, "upgrade ")
	if !ok {
		return true
	}
	var number, count int
	if _, err := fmt.Sscanf(share, "%d/%d", &number, &count); err != nil || number < 1 || number > count {
		t.Fatalf("UPGRADE_PART is %q", part)
	}
	return index%count == number-1
}

func TestUpgradePartsHaveEveryCaseOnce(t *testing.T) {
	for index := range 9 {
		runs := 0
		for number := 1; number <= 4; number++ {
			if inUpgradePart(t, fmt.Sprintf("upgrade %d/4", number), index) {
				runs++
			}
		}
		if runs != 1 || !inUpgradePart(t, "tests", index) || !inUpgradePart(t, "", index) {
			t.Errorf("case %d runs in %d parts", index, runs)
		}
	}
}

// noChange refuses every change of a resource, except for the update of exactly these attributes. It names the attributes, never their values: one can be a secret.
type noChange struct{ except []string }

func (c noChange) CheckPlan(_ context.Context, req plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	var errs []error
	for _, r := range req.Plan.ResourceChanges {
		if r.Change.Actions.NoOp() || r.Change.Actions.Read() {
			continue
		}
		before, _ := r.Change.Before.(map[string]any)
		after, _ := r.Change.After.(map[string]any)
		unknown, _ := r.Change.AfterUnknown.(map[string]any)
		names := map[string]bool{}
		for name := range before {
			names[name] = !reflect.DeepEqual(before[name], after[name])
		}
		for name := range after {
			names[name] = !reflect.DeepEqual(before[name], after[name])
		}
		for name, value := range unknown {
			names[name] = names[name] || value == true
		}
		maps.DeleteFunc(names, func(_ string, changed bool) bool { return !changed })
		changed := slices.Sorted(maps.Keys(names))
		if len(c.except) == 0 || !r.Change.Actions.Update() || !slices.Equal(changed, c.except) {
			errs = append(errs, fmt.Errorf("%s: the plan is %v, for %v", r.Address, r.Change.Actions, changed))
		}
	}
	resp.Error = errors.Join(errs...)
}

// addressIn returns the address of the first resource of this kind in the configuration.
func addressIn(tc upgradeCase) string {
	_, rest, _ := strings.Cut(tc.config, fmt.Sprintf("resource %q \"", tc.name))
	label, _, _ := strings.Cut(rest, `"`)
	return tc.name + "." + label
}

// forget returns the configuration that takes the object out of the state and leaves it on the router.
func forget(tc upgradeCase) string {
	resourceType, name, _ := strings.Cut(tc.importOf, ".")
	before, block, _ := strings.Cut(tc.config, fmt.Sprintf("resource %q %q {", resourceType, name))
	_, after, _ := strings.Cut(block, "\n}\n")
	return before + after + fmt.Sprintf("\nremoved {\n  from = %s\n  lifecycle {\n    destroy = false\n  }\n}\n", tc.importOf)
}

// Every moved name needs an upgrade case, and a resource one with an import and one with a change, or a reason why the test router cannot have it:
// notOnTestRouter["name"], ["name import"] or ["name change"].
func testLaneIsCovered(t *testing.T, served servedNames, cases []upgradeCase, notOnTestRouter map[string]string) {
	t.Helper()
	covered := map[string]bool{}
	for _, tc := range cases {
		covered[tc.name] = true
		covered[tc.name+" change"] = covered[tc.name+" change"] || tc.change != [2]string{}
		covered[tc.name+" import"] = covered[tc.name+" import"] || tc.importID != ""
		if !strings.Contains(tc.config, fmt.Sprintf("resource %q", tc.name)) && !strings.Contains(tc.config, fmt.Sprintf("data %q", tc.name)) {
			t.Errorf("the configuration of a case for %s does not have it", tc.name)
		}
		if tc.importID != "" && !strings.HasPrefix(tc.importOf, tc.name+".") {
			t.Errorf("a case for %s imports %s", tc.name, tc.importOf)
		}
		if tc.change != [2]string{} && !strings.Contains(tc.config+tc.jsonOverride, tc.change[0]) {
			t.Errorf("a case for %s changes %q, which it does not have", tc.name, tc.change[0])
		}
	}
	for _, name := range slices.Concat(served.resources, served.dataSources) {
		if reason := strings.TrimSpace(notOnTestRouter[name]); !covered[name] && reason == "" {
			t.Errorf("%s has no upgrade case", name)
		}
	}
	for _, name := range served.resources {
		for _, what := range []string{" import", " change"} {
			if reason := strings.TrimSpace(notOnTestRouter[name] + notOnTestRouter[name+what]); !covered[name+what] && reason == "" {
				t.Errorf("%s has no upgrade case with%s", name, what)
			}
		}
	}
}
