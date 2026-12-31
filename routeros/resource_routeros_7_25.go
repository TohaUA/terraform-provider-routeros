package routeros

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

// api725Field retains the distinction between configurable arguments and status
// fields from the versioned CLI reference. The checked-in catalog is generated
// from that reference; defaults belong to the router, not to this table.
type api725Field struct {
	Wire                          string
	Kind                          string
	ReadOnly, Required, Sensitive bool
	Enum                          []string
	NumericAlternative            bool
	DecimalPlaces                 int
	// Omit drops a sensitive reply value of an action before anything is stored.
	Omit bool
}

func api725Name(wire string) string {
	return strings.NewReplacer("-", "_", ".", "_").Replace(wire)
}

func api725Property(f api725Field) *schema.Schema {
	p := &schema.Schema{Sensitive: f.Sensitive}
	switch f.Kind {
	case "bool":
		p.Type = schema.TypeBool
	case "int":
		p.Type = schema.TypeInt
	case "set":
		p.Type = schema.TypeSet
		p.Elem = &schema.Schema{Type: schema.TypeString}
	default:
		p.Type = schema.TypeString
	}
	p.Description = fmt.Sprintf("RouterOS `%s` property. See the linked RouterOS 7.25 CLI reference for its syntax and device requirements.", f.Wire)
	if f.ReadOnly {
		p.Computed = true
	} else if f.Required {
		p.Required = true
	} else {
		p.Optional = true
		p.DiffSuppressFunc = AlwaysPresentNotUserProvided
	}
	if p.Type == schema.TypeString && !f.ReadOnly {
		if len(f.Enum) != 0 {
			p.ValidateFunc = validation.StringInSlice(f.Enum, false)
		}
		if f.NumericAlternative {
			p.ValidateFunc = validateUnsigned32Decimal(f.DecimalPlaces)
			if len(f.Enum) != 0 {
				p.ValidateFunc = validation.Any(validation.StringInSlice(f.Enum, false), p.ValidateFunc)
			}
		}
	}
	return p
}

func wifiDistanceValidation(value interface{}, key string) ([]string, []error) {
	s, ok := value.(string)
	if ok && (s == "indoors" || s == "dynamic") {
		return nil, nil
	}
	if ok {
		if _, valid := scaledUnsigned32(s, 3); valid {
			return nil, nil
		}
	}
	return nil, []error{fmt.Errorf("%s must be a distance in kilometers (0..4294967.295), indoors, or dynamic", key)}
}

// RouterOS stores these decimal values as a scaled uint32, truncating excess
// fractional digits. Avoid float rounding at the upper boundary.
func scaledUnsigned32(s string, places int) (uint64, bool) {
	s = strings.TrimPrefix(s, "+")
	whole, fraction, dot := strings.Cut(s, ".")
	if dot && fraction == "" {
		return 0, false
	}
	if whole == "" && dot && fraction != "" {
		whole = "0"
	}
	if whole == "" || strings.Trim(whole, "0123456789") != "" || strings.Trim(fraction, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.ParseUint(whole, 10, 32)
	if err != nil {
		return 0, false
	}
	for i := 0; i < places; i++ {
		n *= 10
		if i < len(fraction) {
			n += uint64(fraction[i] - '0')
		}
		if n > uint64(1<<32-1) {
			return 0, false
		}
	}
	return n, n <= uint64(1<<32-1)
}

func validateUnsigned32Decimal(places int) schema.SchemaValidateFunc {
	return func(value interface{}, key string) ([]string, []error) {
		if s, ok := value.(string); ok {
			if _, valid := scaledUnsigned32(s, places); valid {
				return nil, nil
			}
		}
		return nil, []error{fmt.Errorf("%s must be a non-negative decimal within the RouterOS uint32 range scaled by %d decimal places", key, places)}
	}
}

func wifiDistanceEqual(key, old, next string, d *schema.ResourceData) bool {
	if AlwaysPresentNotUserProvided(key, old, next, d) {
		return true
	}
	a, okA := scaledUnsigned32(old, 3)
	b, okB := scaledUnsigned32(next, 3)
	return okA && okB && a == b
}

func api725Schema(path string) map[string]*schema.Schema {
	return catalogSchema(path, routerOS725Reference[path])
}

func catalogSchema(path string, fields []api725Field) map[string]*schema.Schema {
	s := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath(path),
		MetaId:           PropId(Id),
	}
	var transforms []string
	for _, f := range fields {
		if f.ReadOnly && f.Omit {
			continue
		}
		name := api725Name(f.Wire)
		s[name] = api725Property(f)
		if SnakeToKebab(name) != f.Wire {
			transforms = append(transforms, name+":"+f.Wire)
		}
	}
	if len(transforms) != 0 {
		s[MetaTransformSet] = PropTransformSet(transforms...)
	}
	return s
}

// Add only the release delta to existing schemas. A declared prefix map (for
// example WiFi configuration.*) already covers that group and is kept intact.
func addAPI725Fields(s map[string]*schema.Schema) {
	path := s[MetaResourcePath].Default.(string)
	wanted := make(map[string]bool)
	for _, wire := range routerOS725Additions[path] {
		wanted[wire] = true
	}
	var transforms []string
	if old := s[MetaTransformSet]; old != nil {
		for from, to := range loadTransformSet(old.Default.(string), false) {
			transforms = append(transforms, from+":"+to)
		}
	}
	for _, f := range routerOS725Reference[path] {
		if !wanted[f.Wire] {
			continue
		}
		// Versioned wire renames keep their original Terraform attribute. A
		// second attribute for the new wire name would steal deserialized state.
		renamed := false
		for from, to := range driftAttributeSlice.GetDriftMap(path, false) {
			if to == f.Wire && s[from] != nil {
				renamed = true
				break
			}
		}
		if renamed {
			continue
		}
		name := api725Name(f.Wire)
		if s[name] != nil {
			continue
		}
		if prefix, _, ok := strings.Cut(f.Wire, "."); ok {
			if p := s[api725Name(prefix)]; p != nil && p.Type == schema.TypeMap {
				continue
			}
		}
		f.Required = false // existing Terraform configurations can omit new options
		s[name] = api725Property(f)
		if SnakeToKebab(name) != f.Wire {
			transforms = append(transforms, name+":"+f.Wire)
		}
	}
	if len(transforms) != 0 {
		s[MetaTransformSet] = PropTransformSet(transforms...)
	}
}

type versionedClient interface {
	GetRouterOSVersion() string
}

func requireAPI725(m interface{}) diag.Diagnostics {
	vc, ok := m.(versionedClient)
	if !ok || vc.GetRouterOSVersion() == "" {
		return nil
	}
	ros := vc.GetRouterOSVersion()
	version, err := parseRouterOSVersion(ros)
	if err != nil {
		return diag.FromErr(err)
	}
	minimum, _ := parseRouterOSVersion(routerOS725MinimumVersion)
	if version < minimum {
		return diag.Errorf("This resource requires RouterOS %s or later; connected router runs %s", routerOS725MinimumVersion, ros)
	}
	return nil
}

func api725Guard(f schema.CreateContextFunc) schema.CreateContextFunc {
	return func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		if diags := requireAPI725(m); diags.HasError() {
			return diags
		}
		return f(ctx, d, m)
	}
}

func newAPI725Resource(path, mode string) *schema.Resource {
	s := api725Schema(path)
	if path == "/ip/ssh/known-hosts" {
		// This menu has add/remove/print, but no set operation.
		for name, field := range s {
			if !strings.HasPrefix(name, "___") && !field.Computed {
				field.ForceNew = true
			}
		}
	}
	r := &schema.Resource{
		Description: fmt.Sprintf("Manage `%s`. Requires RouterOS 7.25.1 or later and the corresponding hardware/package. [CLI reference](https://manual.mikrotik.com/docs/7.25/cli-reference%s/).", path, path),
		Schema:      s,
		Importer:    &schema.ResourceImporter{StateContext: ImportStateCustomContext(s)},
	}
	switch mode {
	case "singleton":
		r.Importer.StateContext = schema.ImportStatePassthroughContext
		r.CreateContext = api725Guard(DefaultSystemCreate(s))
		r.ReadContext = schema.ReadContextFunc(api725Guard(schema.CreateContextFunc(DefaultSystemRead(s))))
		r.UpdateContext = schema.UpdateContextFunc(api725Guard(schema.CreateContextFunc(DefaultSystemUpdate(s))))
		r.DeleteContext = DefaultSystemDelete(s)
	case "builtin":
		r.Description += " Manages an existing hardware entry by name; deleting the Terraform resource only forgets it."
		r.CreateContext = api725Guard(DefaultCreateUpdate(s))
		r.ReadContext = DefaultRead(s)
		r.UpdateContext = schema.UpdateContextFunc(api725Guard(schema.CreateContextFunc(DefaultUpdate(s))))
		r.DeleteContext = DefaultSystemDelete(s)
	default:
		r.CreateContext = api725Guard(DefaultCreate(s))
		r.ReadContext = DefaultRead(s)
		r.UpdateContext = schema.UpdateContextFunc(api725Guard(schema.CreateContextFunc(DefaultUpdate(s))))
		r.DeleteContext = DefaultDelete(s)
	}
	if mode == "singleton" {
		r.Description += " Deleting the Terraform resource leaves the settings on the router. Import using any non-empty ID."
	}
	return r
}

func newAPI725Datasource(path string, command bool) *schema.Resource {
	fields := api725Schema(path)
	delete(fields, MetaResourcePath)
	delete(fields, MetaId)
	transforms := fields[MetaTransformSet]
	delete(fields, MetaTransformSet)
	for _, f := range fields {
		f.Optional, f.Required, f.Computed = false, false, true
		f.ValidateFunc, f.DiffSuppressFunc = nil, nil
	}
	fields["id"] = &schema.Schema{Type: schema.TypeString, Computed: true}
	s := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath(path), MetaId: PropId(Id),
		"data": {Type: schema.TypeList, Computed: true, Elem: &schema.Resource{Schema: fields}},
	}
	if transforms != nil {
		s[MetaTransformSet] = transforms
	}
	if command {
		s["arguments"] = &schema.Schema{Type: schema.TypeMap, Optional: true, Sensitive: true,
			Elem: &schema.Schema{Type: schema.TypeString}, Description: "Command selectors, such as `.id` or `numbers`. The command runs only to read operational status."}
	} else {
		s[KeyFilter] = PropFilterRw
	}
	return &schema.Resource{
		Description: fmt.Sprintf("Read `%s` on RouterOS 7.25.1+. [CLI reference](https://manual.mikrotik.com/docs/7.25/cli-reference%s/).", path, path),
		Schema:      s,
		ReadContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			if diags := requireAPI725(m); diags.HasError() {
				return diags
			}
			var rows []MikrotikItem
			if command {
				args := MikrotikItem{}
				for k, v := range d.Get("arguments").(map[string]interface{}) {
					args[k] = v.(string)
				}
				if strings.HasSuffix(path, "/monitor") {
					args["once"] = ""
				}
				if err := m.(Client).SendRequest(crudExecute, &URL{Path: path}, args, &rows); err != nil {
					return diag.FromErr(err)
				}
			} else {
				result, err := ReadItemsFiltered(buildReadFilter(d.Get(KeyFilter).(map[string]interface{})), path, m.(Client))
				if err != nil {
					return diag.FromErr(err)
				}
				rows = *result
			}
			if diags := MikrotikResourceDataToTerraformDatasource(&rows, "data", s, d); diags.HasError() {
				return diags
			}
			d.SetId(path)
			return nil
		},
	}
}

// Commands execute on creation and explicit configuration/trigger changes, never
// on refresh or deletion. Results and arguments can contain credentials.
//
// extra declares arguments that a later release added to the command; the
// caller is responsible for refusing them on routers that lack them.
func newAPI725Action(path string, extra ...api725Field) *schema.Resource {
	// Existing actions are not gated by the 7.26 catalog. A menu moves to
	// newCatalogAction when it declares its 7.26 arguments.
	r := catalogAction(path, append(slices.Clone(routerOS725Reference[path]), extra...), false)
	s := r.Schema
	if path == "/tool/fetch" {
		// RouterOS 7.25 rejects both arguments even when keep-result is false.
		s["output"].ConflictsWith = []string{"keep_result"}
		s["keep_result"].ConflictsWith = []string{"output"}
	}
	if strings.HasPrefix(path, "/app/") {
		s["numbers"].ValidateFunc = func(v interface{}, key string) ([]string, []error) {
			if strings.TrimSpace(v.(string)) == "" {
				return nil, []error{fmt.Errorf("%s must explicitly select at least one App", key)}
			}
			return nil, nil
		}
	}
	r.Description = fmt.Sprintf("Execute `%s` on RouterOS 7.25.1+. Runs on creation or configuration/trigger changes. Refresh does not execute it; deletion only removes state and cannot undo the command. [CLI reference](https://manual.mikrotik.com/docs/7.25/cli-reference%s/).", path, path)
	return r
}

// newCatalogAction runs a console command described by fields. Arguments that
// RouterOS 7.26 added or removed, typed or generic, are checked against the
// connected build before the command runs.
func newCatalogAction(path string, fields []api725Field) *schema.Resource {
	return catalogAction(path, fields, true)
}

// resultOfEachRun lets the plan show the reply as unknown when the command runs again, which every change does. No read
// ever corrects a reply that the plan has promised.
func resultOfEachRun(s map[string]*schema.Schema) {
	var arguments []string
	for name, field := range s {
		if !field.ReadOnly() && !strings.HasPrefix(name, "___") {
			arguments = append(arguments, name)
		}
	}
	for _, field := range s {
		if field.ReadOnly() {
			field.ComputedWhen = arguments
		}
	}
}

func catalogAction(path string, fields []api725Field, gate726 bool) *schema.Resource {
	s := catalogSchema(path, fields)
	for _, f := range fields {
		if !f.ReadOnly {
			// Commands have no device defaults to retain in configuration state.
			// Removing an input is a change and must plan another execution.
			s[api725Name(f.Wire)].DiffSuppressFunc = nil
		}
	}
	s["arguments"] = &schema.Schema{Type: schema.TypeMap, Optional: true, Sensitive: true,
		Elem: &schema.Schema{Type: schema.TypeString}, Description: "Additional command selectors such as `.id` or `numbers`; use exact RouterOS API argument names."}
	s["triggers"] = &schema.Schema{Type: schema.TypeMap, Optional: true, Elem: &schema.Schema{Type: schema.TypeString}, Description: "Changing this map explicitly runs the command again."}
	s["result_json"] = &schema.Schema{Type: schema.TypeString, Computed: true, Sensitive: true, Description: "JSON array containing the command replies. Stored in Terraform state."}
	s[MetaSkipFields] = PropSkipFields("arguments", "triggers")
	resultOfEachRun(s)
	execute := func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		if diags := requireAPI725(m); diags.HasError() {
			return diags
		}
		args, _ := TerraformResourceDataToMikrotik(s, d)
		for _, f := range fields {
			if !f.ReadOnly && d.GetRawConfig().GetAttr(api725Name(f.Wire)).IsNull() {
				// An omitted command argument uses the command's default. Do not
				// send a previous state value or the Terraform type's zero value.
				delete(args, f.Wire)
			}
		}
		for k, v := range d.Get("arguments").(map[string]interface{}) {
			if _, declared := args[k]; declared {
				if gate726 {
					d.Partial(true)
				}
				return diag.Errorf("Command argument %q is configured twice", k)
			}
			args[k] = v.(string)
		}
		if gate726 {
			if diags := checkArguments726(path, args, m.(Client)); diags.HasError() {
				// Nothing ran, so keep the previous state and plan the command again.
				d.Partial(true)
				return diags
			}
		}
		rows := make([]MikrotikItem, 0)
		if err := m.(Client).SendRequest(crudExecute, &URL{Path: path}, args, &rows); err != nil {
			return diag.FromErr(err)
		}
		for _, f := range fields {
			if f.ReadOnly && f.Omit {
				for _, row := range rows {
					delete(row, f.Wire)
				}
			}
		}
		result, err := json.Marshal(rows)
		if err != nil {
			return diag.FromErr(err)
		}
		if err := d.Set("result_json", string(result)); err != nil {
			return diag.FromErr(err)
		}
		for _, f := range fields {
			if f.ReadOnly && !f.Omit {
				if err := d.Set(api725Name(f.Wire), nil); err != nil {
					return diag.FromErr(err)
				}
			}
		}
		if d.Id() == "" {
			d.SetId(UniqueId())
		}
		if len(rows) != 0 {
			// Do not turn arbitrary command output into diagnostics or overwrite
			// configured arguments with echoed values. The complete response is
			// retained only in the sensitive result_json attribute.
			known := MikrotikItem{}
			for _, row := range rows {
				for _, f := range fields {
					if value, ok := row[f.Wire]; ok && f.ReadOnly {
						known[f.Wire] = value
					}
				}
			}
			return MikrotikResourceDataToTerraform(known, s, d)
		}
		return nil
	}
	return &schema.Resource{
		Description: fmt.Sprintf("Execute `%s`. Runs on creation or configuration/trigger changes. Refresh does not execute it; deletion only removes state and cannot undo the command.", path),
		Schema:      s, CreateContext: execute, UpdateContext: schema.UpdateContextFunc(execute),
		ReadContext: func(context.Context, *schema.ResourceData, interface{}) diag.Diagnostics { return nil },
		DeleteContext: func(_ context.Context, d *schema.ResourceData, _ interface{}) diag.Diagnostics {
			d.SetId("")
			return nil
		},
	}
}
