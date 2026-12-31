package routeros

import (
	"context"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

// routerOS726Records is the catalog consulted by the write and command checks.
// Tests replace it, because the pinned catalog holds no device observations.
var routerOS726Records = routerOS726Reference

// routerOS726LegacyInputs are catalog entries that predate 7.26. The snapshot
// lists them because their accepted values changed, so writing them needs no
// 7.26 evidence.
var routerOS726LegacyInputs = map[string][]string{
	"/certificate":                  {"key-size"},
	"/interface/ovpn-client":        {"tls-version"},
	"/interface/ovpn-server/server": {"tls-version"},
	"/interface/sstp-client":        {"tls-version"},
	"/interface/sstp-server/server": {"tls-version"},
	"/ip/service":                   {"tls-version"},
}

// gate726 decides, for one request, which inputs of a menu may be sent to the
// connected router.
type gate726 struct {
	path, operation, raw string
	atLeast726           bool
	c                    Client
	board                *string
	diags                diag.Diagnostics
}

func newGate726(menuPath, operation string, c Client) *gate726 {
	g := &gate726{path: menuPath, operation: operation, c: c}
	if build, ok := c.(interface{ GetRouterOSBuild() string }); ok {
		g.raw = build.GetRouterOSBuild()
	}
	// An unknown build proves neither 7.26 support nor a 7.26 removal.
	if version, err := parseRouterOSVersion(numericRouterOSVersion.FindString(g.raw)); err == nil {
		minimum, _ := parseRouterOSVersion("7.26")
		g.atLeast726 = version >= minimum
	}
	return g
}

// check reports whether wire depends on 7.26 and, if so, whether an
// observation of this build, board, transport and operation proves it works.
func (g *gate726) check(wire string) (gated, supported bool) {
	if g.atLeast726 && slices.Contains(routerOS726Removed[g.path].Params, wire) {
		return true, false
	}
	if slices.Contains(routerOS726LegacyInputs[g.path], wire) {
		return false, false
	}
	menu := routerOS726Records[g.path]
	for _, fields := range menu.Operations {
		gated = gated || slices.ContainsFunc(fields, func(f routerOS726Field) bool {
			return f.Wire == wire && f.Access != "read-only"
		})
	}
	if !gated {
		return false, false
	}
	build, _, _ := strings.Cut(g.raw, " ")
	transport := "rest"
	if g.c.GetTransport() == TransportAPI {
		transport = "api"
	}
	for _, f := range menu.Operations[g.operation] {
		if f.Wire != wire || build == "" || f.Build != build || f.Transport != transport || f.Board != g.boardName() {
			continue
		}
		switch f.Access {
		case "writable":
			supported = true
		case "unsupported":
			return true, false
		}
	}
	return true, supported
}

// boardName is read once, and only when an observation could apply.
func (g *gate726) boardName() string {
	if g.board == nil {
		g.board = new(string)
		res, err := ReadItems(nil, "/system/resource", g.c)
		if err != nil {
			g.diags = append(g.diags, diag.FromErr(err)...)
		} else if len(*res) != 0 {
			*g.board = (*res)[0]["board-name"]
		}
	}
	return *g.board
}

func (g *gate726) reject(name string) {
	build := g.raw
	if build == "" {
		build = "unknown"
	}
	g.diags = append(g.diags, diag.Errorf(
		"%q is not verified for %s on the connected RouterOS build %s; remove it from the configuration", name, g.path, build)...)
}

// writeSchema726 returns the schema to serialize one request with. A configured
// field that the connected router is not verified to accept is an error, and
// nothing may be written. An unconfigured 7.26 field is left out unless it is a
// verified removal, so that state is never written back as a new setting.
// Call it before the first mutation. The shared schema s is never modified.
//
// Adoption of an existing entry uses the same "set" evidence as an update; it
// differs only in having no prior state.
func writeSchema726(s map[string]*schema.Schema, d *schema.ResourceData, c Client, op crudMethod) (map[string]*schema.Schema, diag.Diagnostics) {
	menuPath := s[MetaResourcePath].Default.(string)
	operation := map[crudMethod]string{crudCreate: "add", crudUpdate: "set", crudPost: "set"}[op]
	g := newGate726(menuPath, operation, c)

	// Resolve wire names the way TerraformResourceDataToMikrotik does.
	transforms := map[string]string{}
	if t := s[MetaTransformSet]; t != nil {
		transforms = loadTransformSet(t.Default.(string), false)
	}
	maps.Copy(transforms, driftAttributeSlice.GetDriftMap(menuPath, false))
	rename := func(name string) string {
		if to, ok := transforms[name]; ok {
			return to
		}
		return name
	}

	// omit reports whether an input must stay out of this request.
	omit := func(label, wire, stateKey string, configured bool) bool {
		gated, supported := g.check(wire)
		switch {
		case !gated:
			return false
		case configured:
			if !supported {
				g.reject(label)
			}
			return false
		default:
			return !supported || !d.HasChange(stateKey)
		}
	}

	raw := d.GetRawConfig()
	request := s
	// An omitted input becomes read-only in the request schema: the
	// serializer leaves it out and the reader still stores what the router
	// reports. A skip-field entry would drop it from the read-back as well.
	readOnly := func(name string) {
		copied := *request[name]
		copied.Optional, copied.Computed = false, true
		request = maps.Clone(request)
		request[name] = &copied
	}
	for _, name := range slices.Sorted(maps.Keys(s)) {
		field := s[name]
		if reMetadataFields.MatchString(name) || (field.Computed && !field.Optional) {
			continue
		}
		config := rawConfigAttr(raw, name)
		switch elem := field.Elem.(type) {
		case *schema.Resource:
			block := *elem
			block.Schema = maps.Clone(elem.Schema)
			present := !config.IsNull() && config.IsKnown() && config.LengthInt() != 0
			changed := false
			for _, sub := range slices.Sorted(maps.Keys(elem.Schema)) {
				if elem.Schema[sub].Computed && !elem.Schema[sub].Optional {
					continue
				}
				configured := present && !rawConfigAttr(config.AsValueSlice()[0], sub).IsNull()
				wire := SnakeToKebab(SnakeToKebab(rename(name)) + "." + sub)
				if omit(name+"."+sub, wire, name+".0."+sub, configured) {
					// The serializer skips read-only block fields.
					nested := *elem.Schema[sub]
					nested.Optional, nested.Computed = false, true
					block.Schema[sub] = &nested
					changed = true
				}
			}
			if changed {
				copied := *field
				copied.Elem = &block
				request = maps.Clone(request)
				request[name] = &copied
			}
		default:
			if field.Type != schema.TypeMap {
				wire := SnakeToKebab(rename(name))
				if omit(name, wire, name, !config.IsNull()) {
					readOnly(name)
				}
				continue
			}
			// d.Get holds the configured map, or the prior state without one.
			for _, k := range slices.Sorted(maps.Keys(d.Get(name).(map[string]interface{}))) {
				wire := rename(SnakeToKebab(SnakeToKebab(name) + "." + k))
				// A map is sent whole, so one stale key leaves all of it out.
				if omit(name+"."+k, wire, name, !config.IsNull()) {
					readOnly(name)
					break
				}
			}
		}
	}
	if g.diags.HasError() {
		// Keep the prior state: the planned values never reached the router.
		d.Partial(true)
		return nil, g.diags
	}
	return request, nil
}

// checkArguments726 validates the merged arguments of a command. Observations
// of a command are recorded under its name, the last element of the path.
func checkArguments726(menuPath string, args MikrotikItem, c Client) diag.Diagnostics {
	g := newGate726(menuPath, path.Base(menuPath), c)
	if g.atLeast726 && routerOS726Removed[menuPath].Command {
		return diag.Errorf("Command %s does not exist on the connected RouterOS build %s", menuPath, g.raw)
	}
	for _, wire := range slices.Sorted(maps.Keys(args)) {
		if gated, supported := g.check(wire); gated && !supported {
			g.reject(wire)
		}
	}
	return g.diags
}

// TLS version choices of /ip/service, the OpenVPN client and server and the
// SSTP client and server. Observed on CHR over API and REST: 7.25.3 accepts
// only the legacy pair and answers "input does not match any value of
// tls-version" to the rest; 7.26rc4 accepts all five.
var (
	tlsVersionsLegacy = []string{"any", "only-1.2"}
	tlsVersions726    = []string{"only-1.3", "min-1.2", "min-1.3"}
)

const tlsVersions726Minimum = "7.26"

func validateTLSVersion() schema.SchemaValidateFunc {
	return validation.StringInSlice(append(slices.Clone(tlsVersionsLegacy), tlsVersions726...), false)
}

// checkTLSVersion726 rejects a 7.26 choice on an older router before any
// request is sent. An unknown router version is left to the router.
func checkTLSVersion726(value string, m interface{}) error {
	if !slices.Contains(tlsVersions726, value) {
		return nil
	}
	vc, ok := m.(versionedClient)
	if !ok || vc.GetRouterOSVersion() == "" {
		return nil
	}
	ros := vc.GetRouterOSVersion()
	version, err := parseRouterOSVersion(ros)
	if err != nil {
		return err
	}
	if minimum, _ := parseRouterOSVersion(tlsVersions726Minimum); version < minimum {
		return fmt.Errorf("tls_version %q requires RouterOS %s or later; connected router runs %s, which accepts only %s",
			value, tlsVersions726Minimum, ros, strings.Join(tlsVersionsLegacy, " and "))
	}
	return nil
}

// tlsVersionCustomizeDiff applies checkTLSVersion726 at plan time.
func tlsVersionCustomizeDiff(_ context.Context, d *schema.ResourceDiff, m interface{}) error {
	value, _ := d.Get("tls_version").(string)
	return checkTLSVersion726(value, m)
}

// require726CustomizeDiff refuses, at plan time, attributes that exist only
// from RouterOS 7.26 when they are configured against an older router. An
// unknown router version is left to the router.
func require726CustomizeDiff(attributes ...string) schema.CustomizeDiffFunc {
	return func(_ context.Context, d *schema.ResourceDiff, m interface{}) error {
		vc, ok := m.(versionedClient)
		if !ok || vc.GetRouterOSVersion() == "" {
			return nil
		}
		ros := vc.GetRouterOSVersion()
		version, err := parseRouterOSVersion(ros)
		if err != nil {
			return err
		}
		if minimum, _ := parseRouterOSVersion(tlsVersions726Minimum); version >= minimum {
			return nil
		}
		raw := d.GetRawConfig()
		for _, name := range attributes {
			if raw.IsNull() || !raw.Type().HasAttribute(name) {
				continue
			}
			if v := raw.GetAttr(name); !v.IsNull() {
				return fmt.Errorf("%s requires RouterOS %s or later; connected router runs %s", name, tlsVersions726Minimum, ros)
			}
		}
		return nil
	}
}

// before726 says that the router is known to be older than 7.26.
func before726(m interface{}) bool {
	vc, ok := m.(versionedClient)
	if !ok {
		return false
	}
	version, err := parseRouterOSVersion(vc.GetRouterOSVersion())
	minimum, _ := parseRouterOSVersion(tlsVersions726Minimum)
	return err == nil && version < minimum
}

// without726Inputs returns the schema to serialize a request with: on a router
// older than 7.26 the named attributes become read-only copies, so a value
// left in state by a newer router is never sent. The shared schema s is not
// modified. An unknown router version leaves s as it is.
func without726Inputs(s map[string]*schema.Schema, m interface{}, attributes ...string) map[string]*schema.Schema {
	vc, ok := m.(versionedClient)
	if !ok || vc.GetRouterOSVersion() == "" {
		return s
	}
	version, err := parseRouterOSVersion(vc.GetRouterOSVersion())
	if err != nil {
		return s
	}
	if minimum, _ := parseRouterOSVersion(tlsVersions726Minimum); version >= minimum {
		return s
	}
	request := maps.Clone(s)
	for _, name := range attributes {
		copied := *s[name]
		copied.Optional, copied.Computed = false, true
		request[name] = &copied
	}
	return request
}

// certificateCurve maps the curve name RouterOS 7.26 added to the name every
// build reports. Observed on CHR over API and REST: 7.25.3 rejects secp256r1;
// 7.26rc4 accepts it and reads it back as prime256v1.
func certificateCurve(name string) string {
	if name == "secp256r1" {
		return "prime256v1"
	}
	return name
}

// certificateCurveCustomizeDiff refuses the secp256r1 spelling at plan time on
// a router older than 7.26. An unknown router version is left to the router.
func certificateCurveCustomizeDiff(_ context.Context, d *schema.ResourceDiff, m interface{}) error {
	raw := d.GetRawConfig()
	if raw.IsNull() || !raw.Type().HasAttribute("key_size") {
		return nil
	}
	v := raw.GetAttr("key_size")
	if v.IsNull() || !v.IsKnown() || v.AsString() != "secp256r1" {
		return nil
	}
	vc, ok := m.(versionedClient)
	if !ok || vc.GetRouterOSVersion() == "" {
		return nil
	}
	ros := vc.GetRouterOSVersion()
	version, err := parseRouterOSVersion(ros)
	if err != nil {
		return err
	}
	if minimum, _ := parseRouterOSVersion(tlsVersions726Minimum); version < minimum {
		return fmt.Errorf("key_size \"secp256r1\" requires RouterOS %s or later; connected router runs %s. Use \"prime256v1\", the same curve", tlsVersions726Minimum, ros)
	}
	return nil
}
