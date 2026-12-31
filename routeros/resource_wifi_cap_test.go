package routeros

import (
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// RouterOS ignores an empty value.
func TestWifiCapDatapathIsUnset(t *testing.T) {
	forEachUnsetTransport(t, "routeros_wifi_cap", func(t *testing.T, core *unsetCore) {
		core.router.rows["*1"] = MikrotikItem{}
		enabled := cty.False
		config := unsetConfig{"enabled": enabled, "slaves_datapath": cty.StringVal("a")}
		core.apply(config)
		core.wantNoChange(config)
		core.apply(unsetConfig{"enabled": enabled})
		core.wantUnset("slaves-datapath")
		core.wantNoChange(unsetConfig{"enabled": enabled})
	})
}

func TestAccWifiCapTest_unsetDatapath(t *testing.T) {
	config := func(rest string) string {
		return `
resource "routeros_wifi_datapath" "cap" {
  name = "tf-acc-cap-unset"
}

resource "routeros_wifi_cap" "test" {
  enabled = false
  ` + rest + `
}
`
	}
	const datapath = "slaves_datapath = routeros_wifi_datapath.cap.name"
	testLiveSteps(t, "", "",
		resource.TestStep{Config: config(datapath)},
		resource.TestStep{Config: config("")}, // the plan after it has to be empty
		resource.TestStep{Config: config(datapath)},
		resource.TestStep{Config: config(`slaves_datapath = ""`)},
	)
}
