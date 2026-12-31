package routeros

import (
	"maps"
	"slices"
	"strings"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

const userGroupMenu = "/user-manager/user/group"

// RouterOS 7.26 has allowed-auth-methods and offered-eap-methods in place of outer-auths and inner-auths, and does not print
// the old names any more. This is how it translates them itself, seen on 7.26rc4 for each method after a write with the old
// names, and after an upgrade of a router from 7.25.3.
var (
	userGroupInnerAuths = map[string]string{
		"ttls-pap": "eap-ttls-pap", "ttls-chap": "eap-ttls-chap", "ttls-mschap1": "eap-ttls-mschap1",
		"ttls-mschap2": "eap-ttls-mschap2", "peap-mschap2": "eap-peap-mschap2",
	}
	userGroupOfferedEAP = map[string]string{"eap-tls": "tls", "eap-ttls": "ttls", "eap-peap": "peap", "eap-mschap2": "mschap2"}
	// The tunnels are only offered. What is allowed inside them is an inner method.
	userGroupTunnels = []string{"eap-ttls", "eap-peap"}
)

// userGroupToNew returns the item with the names of RouterOS 7.26. Both old names depend on both new ones, so one that is
// absent counts as empty: the serializer leaves it out only if it is empty in the state and in the configuration.
func userGroupToNew(item MikrotikItem) MikrotikItem {
	outer, hasOuter := item["outer-auths"]
	inner, hasInner := item["inner-auths"]
	if !hasOuter && !hasInner {
		return item
	}
	var allowed, offered []string
	for _, method := range splitWords(outer) {
		if !slices.Contains(userGroupTunnels, method) {
			allowed = append(allowed, method)
		}
		if eap, ok := userGroupOfferedEAP[method]; ok {
			offered = append(offered, eap)
		}
	}
	for _, method := range splitWords(inner) {
		allowed = append(allowed, userGroupInnerAuths[method])
	}
	item = maps.Clone(item)
	delete(item, "outer-auths")
	delete(item, "inner-auths")
	item["allowed-auth-methods"], item["offered-eap-methods"] = strings.Join(allowed, ","), strings.Join(offered, ",")
	return item
}

// normalizeUserGroupRead returns a user group with the names of RouterOS 7.25. eap-tls and eap-mschap2 need both to be allowed
// and to be offered, as the router stores them, so the loss of one of the two shows as a difference.
func normalizeUserGroupRead(item MikrotikItem, s map[string]*schema.Schema) MikrotikItem {
	path, ok := s[MetaResourcePath]
	if !ok || path.Default != userGroupMenu {
		return item
	}
	allowedWord, hasAllowed := item["allowed-auth-methods"]
	offeredWord, hasOffered := item["offered-eap-methods"]
	if !hasAllowed && !hasOffered {
		return item
	}
	allowed, offered := splitWords(allowedWord), splitWords(offeredWord)
	var outer, inner []string
	for _, method := range allowed {
		if eap, ok := userGroupOfferedEAP[method]; ok && !slices.Contains(offered, eap) {
			continue
		}
		if !slices.Contains(slices.Collect(maps.Values(userGroupInnerAuths)), method) {
			outer = append(outer, method)
		}
	}
	for _, tunnel := range userGroupTunnels {
		if slices.Contains(offered, userGroupOfferedEAP[tunnel]) {
			outer = append(outer, tunnel)
		}
	}
	for old, method := range userGroupInnerAuths {
		if slices.Contains(allowed, method) {
			inner = append(inner, old)
		}
	}
	item = maps.Clone(item)
	delete(item, "allowed-auth-methods")
	delete(item, "offered-eap-methods")
	item["outer-auths"], item["inner-auths"] = strings.Join(outer, ","), strings.Join(inner, ",")
	return item
}

func splitWords(list string) []string {
	return strings.FieldsFunc(list, func(r rune) bool { return r == ',' })
}

// userGroupClient writes the names that the connected router has. A router of an unknown version gets the old ones, which
// 7.26rc4 still accepts.
type userGroupClient struct{ unsetClient }

func (c userGroupClient) SendRequest(method crudMethod, url *URL, item MikrotikItem, result interface{}) error {
	if method == crudCreate || method == crudUpdate {
		version, err := parseRouterOSVersion(c.GetRouterOSVersion())
		if minimum, _ := parseRouterOSVersion("7.26"); err == nil && version >= minimum {
			item = userGroupToNew(item)
		}
	}
	return c.Client.SendRequest(method, url, item, result)
}
