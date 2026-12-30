package routeros

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

const releasedVersion = "2.23.0"

// upgradeCase is an existing configuration of a moved resource or data source. Set arguments to empty values too, such as
// `comment = ""`: they are where the libraries differ.
type upgradeCase struct {
	name   string // the resource or data source, which a lane has to serve with the Framework
	config string // without a provider block

	// importID also checks a state that v2.23.0 has imported, for the resource address in importOf.
	importOf, importID string
}

// testUpgrades creates each object with the released provider from the Terraform Registry. Then the new code has to read this
// state and plan nothing, over the API and over REST.
func testUpgrades(t *testing.T, cases []upgradeCase) {
	served := frameworkNames()
	released := map[string]resource.ExternalProvider{"routeros": {Source: "TohaUA/routeros", VersionConstraint: releasedVersion}}
	for _, tc := range cases {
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
					PreApply:             []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				}
				created := resource.TestStep{ExternalProviders: released, Config: config}
				upgraded := resource.TestStep{
					ProtoV6ProviderFactories: testAccProtoV6ProviderFactories, Config: config, ConfigPlanChecks: nothing,
				}
				// One test cannot go back to the released provider after the new code: Terraform has locked another one then.
				all := map[string][]resource.TestStep{"created": {created, upgraded}}
				if tc.importID != "" {
					all["imported"] = []resource.TestStep{
						created,
						{ExternalProviders: released, Config: providerConfig + forget(tc)},
						{
							ExternalProviders: released,
							Config:            config + fmt.Sprintf("\nimport {\n  to = %s\n  id = %q\n}\n", tc.importOf, tc.importID),
							// If v2.23.0 plans a change itself, the case says nothing about the upgrade.
							ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
								plancheck.ExpectResourceAction(tc.importOf, plancheck.ResourceActionNoop),
							}},
						},
						upgraded,
					}
				}
				for name, steps := range all {
					t.Run(name, func(t *testing.T) {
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

// forget returns the configuration that takes the object out of the state and leaves it on the router.
func forget(tc upgradeCase) string {
	resourceType, name, _ := strings.Cut(tc.importOf, ".")
	before, block, _ := strings.Cut(tc.config, fmt.Sprintf("resource %q %q {", resourceType, name))
	_, after, _ := strings.Cut(block, "\n}\n")
	return before + after + fmt.Sprintf("\nremoved {\n  from = %s\n  lifecycle {\n    destroy = false\n  }\n}\n", tc.importOf)
}

// Every moved name needs an upgrade case, or a reason why the test router cannot have it.
func testLaneIsCovered(t *testing.T, served servedNames, cases []upgradeCase, notOnTestRouter map[string]string) {
	t.Helper()
	covered := map[string]bool{}
	for _, tc := range cases {
		covered[tc.name] = true
	}
	for _, name := range slices.Concat(served.resources, served.dataSources) {
		if reason := strings.TrimSpace(notOnTestRouter[name]); !covered[name] && reason == "" {
			t.Errorf("%s has no upgrade case", name)
		}
	}
}
