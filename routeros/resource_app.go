package routeros

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
	"gopkg.in/yaml.v3"
)

// appPollInterval is how often the provider reads an App while it waits for it. Tests shorten it.
var appPollInterval = 2 * time.Second

// appSwitches are the attributes that only the provider uses. RouterOS never gets them.
var appSwitches = []string{"cleanup_on_destroy", "wait_for_running", "adopted"}

// ResourceApp manages a custom definition from YAML, or adopts a catalog entry
// by name. RouterOS owns catalog entries: they cannot be created or removed.
// The YAML remains open to service-level fields such as privileged and runtime
// placeholders; the router interprets those fields.
func ResourceApp() *schema.Resource {
	source := []string{"name", "yaml"}
	s := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/app"), MetaId: PropId(Id),
		"yaml": {
			Type: schema.TypeString, Optional: true, Computed: true, Sensitive: true, ExactlyOneOf: source,
			Description:  "Custom App composition, including name and services. Supports RouterOS service options and runtime placeholders. Stored in Terraform state. Set either `yaml` or `name`.",
			ValidateFunc: validateAppYAML, DiffSuppressFunc: appYAMLEqual, DiffSuppressOnRefresh: true,
		},
		"name": {
			Type: schema.TypeString, Optional: true, Computed: true, ForceNew: true, ExactlyOneOf: source, ValidateFunc: validation.StringIsNotWhiteSpace,
			ComputedWhen: []string{"yaml"},
			Description:  "Name of an existing catalog App to adopt. Terraform enables, disables and configures the App, but never creates or removes its entry. For a custom App the name comes from `yaml`, and this attribute is read-only.",
		},
		"cleanup_on_destroy": {
			Type: schema.TypeBool, Optional: true,
			Description: "Run `/app/cleanup` when Terraform destroys or replaces the resource. This stops the App and **permanently deletes its containers, data and network configuration**. It cannot be undone. Defaults to `false`. It takes effect only after a successful apply: after a failed create or update the state does not turn it on, so that a replacement does not delete data that the App has collected since.",
		},
		"wait_for_running": {
			Type: schema.TypeBool, Optional: true,
			Description: "With `disabled = false`, wait in create and update until the App runs, and fail with its `status` text at the timeout. Defaults to `true`. Set false for an App that does not keep running, such as a one-shot container, or that waits for something Terraform does not provide. After an update, the router can still report the state from before the change, so this does not prove that the new configuration runs.",
		},
		"adopted": {
			Type: schema.TypeBool, Computed: true,
			Description: "Whether the resource adopted a catalog App. Destroy never removes the entry of such an App.",
		},
		"disabled":     {Type: schema.TypeBool, Optional: true, Default: true, Description: "Keep the App disabled. Set false to deploy it. To adopt a catalog App that is enabled, set this explicitly: true stops the App."},
		"network":      {Type: schema.TypeString, Optional: true, ValidateFunc: validation.StringInSlice([]string{"default", "lan", "internal"}, false), DiffSuppressFunc: AlwaysPresentNotUserProvided, Description: "App network: default, lan, or internal."},
		"network_pvid": {Type: schema.TypeInt, Optional: true, ValidateFunc: validation.IntBetween(1, 4094), DiffSuppressFunc: AlwaysPresentNotUserProvided, Description: "Port VLAN ID for the application's virtual Ethernet interface."},
	}
	for _, name := range []string{"auto_update", "network_outgoing_access", "use_https"} {
		s[name] = api725Property(api725Field{Wire: SnakeToKebab(name), Kind: "bool"})
	}
	for _, name := range []string{"container_command_lines", "devices", "environment", "extra_mounts", "firewall_redirects", "required_hw_devices", "required_mounts", "secrets"} {
		s[name] = api725Property(api725Field{Wire: SnakeToKebab(name), Kind: "string", Sensitive: name == "environment" || name == "secrets" || name == "container_command_lines"})
	}
	for _, name := range []string{"description", "category", "project_page", "default_credentials", "default_network", "app_store_url", "interface", "ip_address", "ui_url", "status", "memory_current", "cpu_usage", "app_size", "data_size", "variables_to_use_in_environment"} {
		s[name] = api725Property(api725Field{Wire: SnakeToKebab(name), Kind: "string", ReadOnly: true, Sensitive: name == "default_credentials"})
	}
	for _, name := range []string{"running", "custom", "from_app_store"} {
		s[name] = api725Property(api725Field{Wire: SnakeToKebab(name), Kind: "bool", ReadOnly: true})
	}
	// Any setting can change what the router reports, and an update waits until a deployed App runs.
	var settings []string
	for name, field := range s {
		if field.Optional && !slices.Contains([]string{MetaResourcePath, MetaId, "name", "cleanup_on_destroy", "wait_for_running"}, name) {
			settings = append(settings, name)
		}
	}
	for name, field := range s {
		if field.Computed && !field.Optional && !slices.Contains([]string{"adopted", "app_store_url", "custom", "from_app_store"}, name) {
			field.ComputedWhen = settings
			if slices.Contains([]string{"category", "default_network", "description", "project_page"}, name) {
				field.ComputedWhen = []string{"yaml"} // they come from the composition
			}
		}
	}

	// /app/add and /app/set accept none of these; name is still read back.
	request := maps.Clone(s)
	for _, name := range append([]string{"name"}, appSwitches...) {
		field := *s[name]
		field.Optional, field.Computed = false, true
		request[name] = &field
	}

	save := func(row MikrotikItem, d *schema.ResourceData) diag.Diagnostics {
		d.SetId(row.GetID(Id))
		diags := MikrotikResourceDataToTerraform(row, s, d)
		if !BoolFromMikrotikJSON(row["custom"]) {
			if err := d.Set("adopted", true); err != nil {
				diags = append(diags, diag.FromErr(err)...)
			}
		}
		return diags
	}
	read := func(_ context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		row, err := findApp(d, m.(Client))
		if err != nil {
			return diag.FromErr(err)
		}
		if row == nil {
			d.SetId("")
			return nil
		}
		known := d.Get("name").(string)
		diags := save(row, d)
		if err := checkAppName(known, row, d); err != nil {
			// Keep the known name, or the refresh before a destroy would hide the difference.
			if err := d.Set("name", known); err != nil {
				return append(diags, diag.FromErr(err)...)
			}
			diags = append(diags, diag.Diagnostic{Severity: diag.Warning, Summary: err.Error()})
		}
		return diags
	}
	// asConfigured leaves the settings that only the router has set out of a request. The router refuses some of its own values,
	// such as those of firewall-redirects.
	asConfigured := func(d *schema.ResourceData) map[string]*schema.Schema {
		configured := maps.Clone(request)
		for name, field := range request {
			if field.Optional && field.Default == nil && rawConfigAttr(d.GetRawConfig(), name).IsNull() {
				readOnly := *field
				readOnly.Optional, readOnly.Computed = false, true
				configured[name] = &readOnly
			}
		}
		return configured
	}
	// settle reads the App after a write, which can also rename a custom App.
	settle := func(ctx context.Context, d *schema.ResourceData, m interface{}, wait bool) diag.Diagnostics {
		var row MikrotikItem
		var err error
		if wait {
			row, err = waitForApp(ctx, d, m.(Client), "reach the running state", func(row MikrotikItem) bool {
				return BoolFromMikrotikJSON(row["running"]) && row["status"] == ""
			})
		} else {
			row, err = findApp(d, m.(Client))
		}
		var diags diag.Diagnostics
		switch {
		case row != nil:
			diags = save(row, d)
		case err == nil:
			d.SetId("")
		}
		if err != nil {
			diags = append(diags, diag.FromErr(err)...)
		}
		return diags
	}
	adopt := func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		name, wait := d.Get("name").(string), waitsForApp(d)
		rows, err := ReadItems(&ItemId{Name, name}, "/app", m.(Client))
		if err != nil {
			return diag.FromErr(err)
		}
		if len(*rows) != 1 {
			return diag.Errorf("Found %d Apps with the name %q, want one. The catalog lists only Apps for the architecture and board of the router. Set yaml instead of name to create a custom App", len(*rows), name)
		}
		row := (*rows)[0]
		if !isCatalogApp(row) {
			return diag.Errorf("App %q is a custom App. name adopts catalog Apps only; set yaml and import the App instead", name)
		}
		if !BoolFromMikrotikJSON(row["disabled"]) && rawConfigAttr(d.GetRawConfig(), "disabled").IsNull() {
			return diag.Errorf("App %q is enabled, and disabled defaults to true, which would stop it. Set disabled = false to keep it enabled, or disabled = true to stop it", name)
		}
		if err := d.Set("adopted", true); err != nil {
			return diag.FromErr(err)
		}
		item, _ := TerraformResourceDataToMikrotik(request, d)
		if _, err := UpdateItem(&ItemId{Id, row.GetID(Id)}, "/app", item, m.(Client)); err != nil {
			return diag.FromErr(err)
		}
		diags := settle(ctx, d, m, wait)
		if diags.HasError() {
			// A saved ID would make the resource tainted, and the replacement could
			// clean up data that was there before the adoption. Adopting again is safe.
			d.SetId("")
		}
		return diags
	}
	create := func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		wait := waitsForApp(d)
		if ds := ResourceCreate(ctx, request, d, m); ds.HasError() {
			return ds
		}
		if err := d.Set("custom", true); err != nil {
			return diag.FromErr(err)
		}
		return settle(ctx, d, m, wait)
	}
	update := func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		if ds := requireAPI725(m); ds.HasError() {
			return ds
		}
		row, err := findApp(d, m.(Client))
		if err != nil {
			return diag.FromErr(err)
		}
		if row == nil {
			return diag.Errorf("App no longer exists")
		}
		if !BoolFromMikrotikJSON(row["custom"]) && !rawConfigAttr(d.GetRawConfig(), "yaml").IsNull() {
			return diag.Errorf("yaml manages custom Apps only; this ID belongs to a catalog App")
		}
		if !changesApp(s, d) {
			return read(ctx, d, m)
		}
		d.SetId(row.GetID(Id))
		wait := waitsForApp(d)
		// RouterOS disables an App when its composition changes, also with disabled=no in the same command.
		enable := d.HasChange("yaml") && !d.Get("disabled").(bool)
		if ds := ResourceUpdate(ctx, asConfigured(d), d, m); ds.HasError() {
			return ds
		}
		if enable {
			if err := enableApp(ctx, d, m.(Client)); err != nil {
				return diag.Errorf("the App has its new composition, but it could not be enabled again: %s", err)
			}
		}
		return settle(ctx, d, m, wait)
	}

	return &schema.Resource{
		Description: "Manage an App on RouterOS 7.25.1 or later with the container package and container device mode enabled: a custom App from `yaml`, or a catalog App adopted by `name`. Disabled by default. With `disabled = false`, create and update wait until the App runs, unless `wait_for_running` is false. " +
			"Destroy removes a custom definition using /app/remove, and leaves a catalog App as it is. Neither removes the App data unless `cleanup_on_destroy` is true. YAML, environment, and secrets remain in Terraform state. [Apps documentation](https://manual.mikrotik.com/docs/7.25/containers/apps/).\n\n" +
			"~> An enabled App creates firewall and NAT objects on its own: one destination NAT rule for each mapped port, a source NAT masquerade rule for the internal network, and a mangle drop rule with `network_outgoing_access = false`. It also creates a VETH interface, a bridge port and, with `use_https = true`, a reverse proxy rule. These objects appear next to the rules that Terraform manages and are not in its state.\n\n" +
			"~> **Upgrade note:** earlier versions did not wait for the App. The next create or update of an App with `disabled = false` that never reaches the running state now blocks until the timeout (20 minutes) and fails. Examples are a one-shot container, or an App that waits for a router address. Set `wait_for_running = false` for such an App.",
		Schema: s,
		CreateContext: api725Guard(func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			if rawConfigAttr(d.GetRawConfig(), "yaml").IsNull() {
				return adopt(ctx, d, m)
			}
			diags := create(ctx, d, m)
			if diags.HasError() && d.Id() != "" && d.Get("cleanup_on_destroy").(bool) {
				// Terraform replaces the tainted resource, and the App can run by then.
				if err := d.Set("cleanup_on_destroy", false); err != nil {
					diags = append(diags, diag.FromErr(err)...)
				}
			}
			return diags
		}),
		ReadContext: read,
		UpdateContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			before, after := d.GetChange("cleanup_on_destroy")
			diags := update(ctx, d, m)
			if diags.HasError() && after.(bool) && !before.(bool) {
				if err := d.Set("cleanup_on_destroy", false); err != nil {
					diags = append(diags, diag.FromErr(err)...)
				}
			}
			return diags
		},
		DeleteContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			row, err := findApp(d, m.(Client))
			if err != nil {
				return diag.FromErr(err)
			}
			if row == nil {
				d.SetId("")
				return nil
			}
			if err := checkAppName(d.Get("name").(string), row, d); err != nil {
				return diag.FromErr(err)
			}
			d.SetId(row.GetID(Id))
			if d.Get("cleanup_on_destroy").(bool) {
				if err := cleanupApp(ctx, d, m.(Client)); err != nil {
					return diag.FromErr(err)
				}
			}
			if isAdoptedApp(d) {
				d.SetId("")
				return nil
			}
			return ResourceDelete(ctx, s, d, m)
		},
		CustomizeDiff: appSourceCustomizeDiff,
		Importer:      &schema.ResourceImporter{StateContext: ImportStateCustomContext(s)},
		Timeouts: &schema.ResourceTimeout{
			Create: schema.DefaultTimeout(20 * time.Minute),
			Update: schema.DefaultTimeout(20 * time.Minute),
			Delete: schema.DefaultTimeout(5 * time.Minute),
		},
	}
}

// isCatalogApp tells whether RouterOS owns the entry: a built-in App, or one from an App store.
func isCatalogApp(row MikrotikItem) bool {
	return !BoolFromMikrotikJSON(row["custom"]) || BoolFromMikrotikJSON(row["from-app-store"])
}

// isAdoptedApp tells the same about the state. The flags are not enough: before
// adoption existed, yaml could manage an imported App from an App store that is
// also flagged as custom. That state has no adopted, and stays a custom App.
func isAdoptedApp(d interface{ Get(string) interface{} }) bool {
	return d.Get("adopted").(bool) || (d.Get("name").(string) != "" && !d.Get("custom").(bool))
}

// waitsForApp tells whether a write waits until the App runs. That is the default
// for an enabled App. The schema has no default, or an upgrade would plan a change.
// Call it before the write, because the reply can replace the planned disabled.
func waitsForApp(d *schema.ResourceData) bool {
	if d.Get("disabled").(bool) {
		return false
	}
	if v := rawConfigAttr(d.GetRawConfig(), "wait_for_running"); !v.IsNull() && v.IsKnown() {
		return v.True()
	}
	return true
}

// changesApp tells whether an update has something for the router. A needless
// set could restart the App. HasChange does not see a change from null to false.
func changesApp(s map[string]*schema.Schema, d *schema.ResourceData) bool {
	state, config := d.GetRawState(), d.GetRawConfig()
	if state.IsNull() || d.HasChangesExcept(appSwitches...) {
		return true
	}
	for name, field := range s {
		if field.Optional && !slices.Contains(appSwitches, name) &&
			rawConfigAttr(state, name).IsNull() && !rawConfigAttr(config, name).IsNull() {
			return true
		}
	}
	return false
}

// appConflict means that the state and the router disagree on which App this is. A retry does not help.
type appConflict string

func (e appConflict) Error() string { return string(e) }

// findApp returns nil if the App is gone. An adopted App is found by its name,
// because the catalog belongs to the router and nothing promises stable IDs.
func findApp(d *schema.ResourceData, c Client) (MikrotikItem, error) {
	name, adopted := d.Get("name").(string), isAdoptedApp(d)
	id := &ItemId{Id, d.Id()}
	if adopted {
		id = &ItemId{Name, name}
	}
	rows, err := ReadItems(id, "/app", c)
	if err != nil || len(*rows) == 0 {
		return nil, err
	}
	if len(*rows) > 1 {
		return nil, appConflict(fmt.Sprintf("found %d Apps with the name %q, so it is not known which one this resource manages; rename or remove the others", len(*rows), name))
	}
	row := (*rows)[0]
	switch {
	case adopted && !isCatalogApp(row):
		return nil, appConflict(fmt.Sprintf("the state has the catalog App %q, but the router now has a custom App with this name; remove the resource from the state", name))
	case !adopted && d.Get("custom").(bool) && !BoolFromMikrotikJSON(row["custom"]):
		return nil, appConflict("the state has a custom App, but its ID now belongs to a catalog App; remove the resource from the state")
	}
	return row, nil
}

// checkAppName compares the name in the state with a custom App that was found by its ID.
func checkAppName(known string, row MikrotikItem, d *schema.ResourceData) error {
	if known == "" || known == row["name"] || isAdoptedApp(d) {
		return nil
	}
	return appConflict(fmt.Sprintf("the state has the App %q, but its ID %s now belongs to the App %q, so Terraform does not clean up or remove it. "+
		"If this is the same App with a new name, remove the resource from the state and import it again", known, row.GetID(Id), row["name"]))
}

// waitForApp returns the last row it read, also with an error. Read errors do
// not end the wait: the router is busy, and the new bridge port can interrupt
// the connection.
func waitForApp(ctx context.Context, d *schema.ResourceData, c Client, goal string, done func(MikrotikItem) bool) (MikrotikItem, error) {
	var last MikrotikItem
	var readErr error
	err := waitUntil(ctx, appPollInterval, func() (bool, error) {
		row, err := findApp(d, c)
		var conflict appConflict
		if errors.As(err, &conflict) {
			return false, err
		}
		if readErr = err; err != nil {
			return false, nil
		}
		if row == nil {
			return false, fmt.Errorf("the App was removed while Terraform waited for it to %s", goal)
		}
		last = row
		return done(row), nil
	})
	switch {
	case err == nil || ctx.Err() == nil || !errors.Is(err, ctx.Err()):
		return last, err
	case readErr != nil:
		return last, fmt.Errorf("the App did not %s: %w; the last read failed: %w", goal, err, readErr)
	default:
		return last, fmt.Errorf("the App %q did not %s: %w; status: %q, running: %t, disabled: %t, app-size: %q, data-size: %q", last["name"], goal, err,
			last["status"], BoolFromMikrotikJSON(last["running"]), BoolFromMikrotikJSON(last["disabled"]), last["app-size"], last["data-size"])
	}
}

// enableApp enables an App after a change of its composition. RouterOS stops a running App first, and refuses disabled=no until
// it has disabled the App itself. An App that is still enabled after some reads was not stopped.
func enableApp(ctx context.Context, d *schema.ResourceData, c Client) error {
	reads := 0
	row, err := waitForApp(ctx, d, c, "stop for its new composition", func(row MikrotikItem) bool {
		reads++
		return BoolFromMikrotikJSON(row["disabled"]) || reads > 5 && row["status"] != "stopping"
	})
	if err != nil || !BoolFromMikrotikJSON(row["disabled"]) {
		return err
	}
	_, err = UpdateItem(&ItemId{Id, d.Id()}, "/app", MikrotikItem{"disabled": "no"}, c)
	return err
}

// cleanupApp runs /app/cleanup and waits for its end. RouterOS 7.25.3 and 7.26rc4 show the status `stopping`, then `cleanup`,
// and then none. The next list of files had no data of the App. The flags are not enough: a disabled App has the same ones,
// but still has its containers. The sizes say nothing, as they keep their last value. Until the end the entry must stay, as
// nothing else leads to the data. If an App has no containers before, a cleanup that the router accepts but ignores looks
// like a finished one.
func cleanupApp(ctx context.Context, d *schema.ResourceData, c Client) error {
	var rows []MikrotikItem
	if err := c.SendRequest(crudExecute, &URL{Path: "/app/cleanup"}, MikrotikItem{"numbers": d.Id()}, &rows); err != nil {
		return err
	}
	_, err := waitForApp(ctx, d, c, "finish /app/cleanup", func(row MikrotikItem) bool {
		return BoolFromMikrotikJSON(row["disabled"]) && !BoolFromMikrotikJSON(row["running"]) && row["status"] == "" && !hasAppContainers(row)
	})
	return err
}

// hasAppContainers reads the list of `service:container:image`, where the container is `none` if the service has none.
func hasAppContainers(row MikrotikItem) bool {
	return slices.ContainsFunc(strings.Split(row["container-command-lines"], ","), func(service string) bool {
		fields := strings.SplitN(service, ":", 3)
		return len(fields) == 3 && fields[1] != "none"
	})
}

// appSourceCustomizeDiff keeps an existing resource on the kind of App it has.
func appSourceCustomizeDiff(_ context.Context, d *schema.ResourceDiff, _ interface{}) error {
	name, _ := d.GetChange("name")
	if d.Id() == "" || name.(string) == "" {
		return nil
	}
	adopted := isAdoptedApp(d)
	byName := !rawConfigAttr(d.GetRawConfig(), "name").IsNull()
	switch {
	case !adopted && byName && !d.HasChange("name"):
		if d.Get("from_app_store").(bool) {
			// An import cannot know that the configuration uses name.
			return d.SetNew("adopted", true)
		}
		return fmt.Errorf("name adopts catalog Apps only, but %q is a custom App; set yaml instead", name)
	case adopted && !byName && d.HasChange("yaml"):
		return d.ForceNew("yaml")
	case adopted && !byName:
		return fmt.Errorf("%q is a catalog App; set name instead of yaml", name)
	}
	return nil
}

func decodeAppYAML(s string) (map[string]interface{}, error) {
	decoder := yaml.NewDecoder(strings.NewReader(s))
	var value map[string]interface{}
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	var extra interface{}
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("expected one YAML document")
	}
	return value, nil
}

func validateAppYAML(v interface{}, key string) ([]string, []error) {
	value, err := decodeAppYAML(v.(string))
	if err == nil {
		name, _ := value["name"].(string)
		services, _ := value["services"].(map[string]interface{})
		if strings.TrimSpace(name) != "" && len(services) != 0 {
			return nil, nil
		}
	}
	// Parser errors can quote a source line containing credentials.
	return nil, []error{fmt.Errorf("%s must be one YAML mapping with a non-empty name and services mapping", key)}
}

func appYAMLEqual(_ string, old, new string, _ *schema.ResourceData) bool {
	a, err := decodeAppYAML(old)
	if err != nil {
		return false
	}
	b, err := decodeAppYAML(new)
	return err == nil && reflect.DeepEqual(a, b)
}

func ResourceAppSettings() *schema.Resource {
	s := map[string]*schema.Schema{MetaResourcePath: PropResourcePath("/app/settings"), MetaId: PropId(Id)}
	for _, name := range []string{"disk", "router_ip", "lan_bridge", "media_path", "download_path", "registry_mirrors", "app_store_urls"} {
		s[name] = api725Property(api725Field{Wire: SnakeToKebab(name), Kind: "string", Sensitive: name == "registry_mirrors" || name == "app_store_urls"})
	}
	for _, name := range []string{"auto_update", "show_in_webfig"} {
		s[name] = api725Property(api725Field{Wire: SnakeToKebab(name), Kind: "bool"})
	}
	for _, name := range []string{"assumed_router_ip", "assumed_lan_bridge", "assumed_media_path", "assumed_download_path", "certificate_status", "certificate"} {
		s[name] = api725Property(api725Field{Wire: SnakeToKebab(name), Kind: "string", ReadOnly: true})
	}
	for name, settings := range map[string][]string{
		"assumed_router_ip": {"router_ip"}, "assumed_lan_bridge": {"lan_bridge"},
		"assumed_media_path": {"disk", "media_path"}, "assumed_download_path": {"disk", "download_path", "media_path"},
	} {
		s[name].ComputedWhen = settings
	}
	return &schema.Resource{
		Description: "Manage global App storage, networking, and registry settings on RouterOS 7.25.1 or later with the container package. Does not run the interactive setup wizard or format disks. Destroy leaves settings on the router. Import with any non-empty ID.",
		Schema:      s, CreateContext: api725Guard(DefaultSystemCreate(s)), ReadContext: DefaultSystemRead(s), UpdateContext: schema.UpdateContextFunc(api725Guard(schema.CreateContextFunc(DefaultSystemUpdate(s)))), DeleteContext: DefaultSystemDelete(s),
		Importer: &schema.ResourceImporter{StateContext: schema.ImportStatePassthroughContext},
	}
}
