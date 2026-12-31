package routeros

import (
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
)

const (
	testZerotierPublic   = "aabbccddee:0:public"
	testZerotierIdentity = testZerotierPublic + ":example-private-part"
)

func TestZerotierIdentityIsSensitive(t *testing.T) {
	block := testProviderSchema(t, testMuxServer(t, Provider())).ResourceSchemas["routeros_zerotier"].Block
	if !announcedAttribute(block, "identity").Sensitive {
		t.Error("identity holds the secret key and is not Sensitive")
	}
	if announcedAttribute(block, "identity_public").Sensitive {
		t.Error("identity_public has no secret and is Sensitive")
	}
}

func TestZerotierIdentityStaysOutOfTheLog(t *testing.T) {
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			client := (&unsetRouter{rows: map[string]MikrotikItem{}}).client(t, transport)
			logs := logRequests(t, client)

			item := MikrotikItem{"name": "zt1", "identity": testZerotierIdentity, "identity.public": testZerotierPublic}
			if err := client.SendRequest(crudCreate, &URL{Path: "/zerotier"}, item, &MikrotikItem{}); err != nil {
				t.Fatal(err)
			}
			rows, err := ReadItemsFiltered([]string{"identity=" + testZerotierIdentity}, "/zerotier", client)
			if err != nil {
				t.Fatal(err)
			}
			if len(*rows) != 1 || (*rows)[0]["identity"] != testZerotierIdentity {
				t.Errorf("the router has %v", *rows)
			}
			if strings.Contains(logs.String(), "example-private-part") {
				t.Errorf("the log has the secret key: %s", logs)
			}
			if !strings.Contains(logs.String(), testZerotierPublic) {
				t.Errorf("the log hides the public identity: %s", logs)
			}
		})
	}
}

// A read stores the identity that the router made. Generated configuration leaves a sensitive attribute out, and that must
// neither plan a change nor send the stored value, which can be a mask.
func TestZerotierIdentityWithoutConfiguration(t *testing.T) {
	forEachUnsetTransport(t, "routeros_zerotier", func(t *testing.T, core *unsetCore) {
		config := unsetConfig{"name": cty.StringVal("zt1")}
		core.apply(config)
		core.router.hand(MikrotikItem{"identity": testZerotierIdentity, "identity.public": testZerotierPublic})
		core.wantNoChange(config)
		if got := core.state.GetAttr("identity_public"); !got.RawEquals(cty.StringVal(testZerotierPublic)) {
			t.Errorf("identity_public = %#v", got)
		}

		config["comment"] = cty.StringVal("changed")
		core.apply(config)
		if args, _ := core.router.lastSet(t); args["identity"] != "" {
			t.Error("the update sent the identity from the state")
		}

		config["identity"] = cty.StringVal(testZerotierIdentity)
		core.wantNoChange(config)
	})
}
