package routeros

import (
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// testAccRequire726 skips a 7.26 acceptance test on the stable-release job.
// On the 7.26 job ROS_VERSION names the candidate build, so the test runs and
// testAccCheckBuild then requires the router to report exactly that build.
func testAccRequire726(t *testing.T) {
	t.Helper()
	if os.Getenv("TF_ACC") == "" {
		return // resource.Test skips by itself
	}
	if v := os.Getenv("ROS_VERSION"); !strings.HasPrefix(v, "7.26") {
		t.Skipf("needs a RouterOS 7.26 router, ROS_VERSION=%q", v)
	}
}

// TestAccRouterOS726Build proves the 7.26 job talks to the build it claims,
// on both transports, before any 7.26 observation is trusted.
func TestAccRouterOS726Build(t *testing.T) {
	testAccRequire726(t)
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{{
					Config: testAccDatasourceSystemResourceConfig(),
					Check:  testAccCheckBuild(t, name, nil),
				}},
			})
		})
	}
}
