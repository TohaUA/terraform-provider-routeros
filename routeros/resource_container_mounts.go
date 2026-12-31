package routeros

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

var reRouterOSId = regexp.MustCompile(`^\*[0-9A-Fa-f]+$`)

// https://manual.mikrotik.com/docs/7.25/cli-reference/container/mounts/
func ResourceContainerMounts() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/container/mounts"),
		MetaId:           PropId(Id),
		// An alias that only Terraform knows.
		MetaSkipFields: PropSkipFields("name"),

		KeyDisabled: PropDisabledRw,
		"dst": {
			Type:             schema.TypeString,
			Required:         true,
			DiffSuppressFunc: pathEqual,
			Description:      "Specifies destination path of the mount, which points to defined location in container",
		},
		"list": {
			Type:         schema.TypeString,
			Optional:     true,
			Computed:     true,
			ExactlyOneOf: []string{"list", "name"},
			ValidateFunc: validation.StringIsNotEmpty,
			Description: "Name of the mount list. Several mounts can have the same list, and a container uses all of them " +
				"through its `mountlists`.",
		},
		"mode": {
			Type:             schema.TypeString,
			Optional:         true,
			ValidateFunc:     validation.StringInSlice([]string{"rw", "ro", "rw,noexec", "ro,noexec"}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
			Description:      "Access to the mount: `rw`, `ro`, `rw,noexec` or `ro,noexec`.",
		},
		"name": {
			Type:         schema.TypeString,
			Optional:     true,
			Computed:     true,
			ExactlyOneOf: []string{"list", "name"},
			ValidateFunc: validation.StringIsNotEmpty,
			Deprecated:   "RouterOS 7.21 replaced the name of a mount with a list name. Use list instead.",
			Description:  "Former name of `list`, with the same value.",
		},
		"src": {
			Type:     schema.TypeString,
			Required: true,
			// RouterOS takes an empty path for its root.
			DiffSuppressFunc: func(_, old, new string, _ *schema.ResourceData) bool { return old != "" && samePath(old, new) },
			Description:      "Specifies source path of the mount, which points to a RouterOS location",
		},
	}

	read := func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		if diags := resolveMountId(d, m); diags.HasError() || d.Id() == "" {
			return diags
		}
		diags := ResourceRead(ctx, resSchema, d, m)
		if d.Id() != "" && !diags.HasError() {
			_ = d.Set("name", d.Get("list"))
		}
		return diags
	}

	// The plan cannot fill in the list if the name was still unknown.
	useName := func(d *schema.ResourceData) {
		if !rawConfigAttr(d.GetRawConfig(), "name").IsNull() {
			_ = d.Set("list", d.Get("name"))
		}
	}

	return &schema.Resource{
		CreateContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			useName(d)
			if diags := refuseMountTwice(d, m); diags.HasError() {
				return diags
			}
			if diags := ResourceCreate(ctx, resSchema, d, m); diags.HasError() {
				return diags
			}
			return read(ctx, d, m)
		},
		ReadContext: read,
		UpdateContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			if diags := resolveMountId(d, m); diags.HasError() {
				return diags
			}
			if d.Id() == "" {
				return diag.FromErr(errorNoLongerExists)
			}
			useName(d)
			if diags := ResourceUpdate(ctx, resSchema, d, m); diags.HasError() {
				return diags
			}
			return read(ctx, d, m)
		},
		DeleteContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			if diags := resolveMountId(d, m); diags.HasError() || d.Id() == "" {
				return diags
			}
			return ResourceDelete(ctx, resSchema, d, m)
		},
		CustomizeDiff: mountListCustomizeDiff,

		Importer: &schema.ResourceImporter{
			StateContext: importByList(resSchema),
		},

		Schema: resSchema,
	}
}

// mountListCustomizeDiff plans the same value for list and name.
func mountListCustomizeDiff(_ context.Context, d *schema.ResourceDiff, _ interface{}) error {
	from, to := "list", "name"
	if rawConfigAttr(d.GetRawConfig(), from).IsNull() {
		from, to = to, from
	}
	switch {
	// A state from before the lists has no list. The next read adds it, which is not a change.
	case d.Id() != "" && !d.HasChange(from):
		return nil
	case !d.NewValueKnown(from):
		return d.SetNewComputed(to)
	default:
		return d.SetNew(to, d.Get(from))
	}
}

// refuseMountTwice protects a mount that the state has lost. A former provider version removes it from the state on a
// router without mount names.
func refuseMountTwice(d *schema.ResourceData, m interface{}) diag.Diagnostics {
	list, dst := d.Get("list").(string), d.Get("dst").(string)
	res, err := ReadItemsFiltered([]string{"list=" + list}, "/container/mounts", m.(Client))
	if err != nil {
		return diag.FromErr(err)
	}
	for _, mount := range *res {
		if samePath(mount["dst"], dst) {
			return diag.Errorf("the list %q already has a mount for %q. If no resource manages it, use the name of this "+
				"resource in: terraform import routeros_container_mounts.<name> %q. Do not import it if this apply is about to "+
				"delete it: for a replacement, remove create_before_destroy, and for a renamed resource, add a moved block",
				list, dst, mount.GetID(Id))
		}
	}
	return nil
}

// resolveMountId replaces the ID of a state from before the lists, which is the name of the mount. RouterOS 7.21 made that
// name the list. The ID becomes empty if no mount of the list has the src or the dst of the state: then the mount is gone.
func resolveMountId(d *schema.ResourceData, m interface{}) diag.Diagnostics {
	if reRouterOSId.MatchString(d.Id()) {
		return nil
	}
	prior := func(name string) string {
		old, _ := d.GetChange(name)
		return old.(string)
	}
	// The former provider kept the old ID when it renamed a mount.
	list := prior("name")
	if list == "" {
		list = d.Id()
	}

	res, err := ReadItemsFiltered([]string{"list=" + list}, "/container/mounts", m.(Client))
	if err != nil {
		return diag.FromErr(err)
	}
	// Somebody can have added other mounts to the list since, or have changed one part of this one.
	var similar, mounts []MikrotikItem
	for _, mount := range *res {
		src, dst := samePath(mount["src"], prior("src")), samePath(mount["dst"], prior("dst"))
		if src || dst {
			similar = append(similar, mount)
		}
		if src && dst {
			mounts = append(mounts, mount)
		}
	}
	if len(similar) == 1 {
		mounts = similar
	}

	switch {
	case len(similar) == 0:
		d.SetId("")
	case len(mounts) == 1:
		d.SetId(mounts[0].GetID(Id))
	default:
		return diag.Errorf("the state identifies the mount by its former name %q, but that list now has %d mounts and not "+
			"exactly one of them matches the src and dst in the state. Remove the resource from the state and import the "+
			"right mount by its .id", list, len(*res))
	}
	return nil
}

// importByList searches by the list unless the import ID names another property. RouterOS has no name in these menus.
func importByList(s map[string]*schema.Schema) schema.StateContextFunc {
	search := ImportStateCustomContext(s)
	return func(ctx context.Context, d *schema.ResourceData, m interface{}) ([]*schema.ResourceData, error) {
		id := strings.TrimPrefix(d.Id(), "name=")
		if id != "" && !strings.HasPrefix(id, "*") && !strings.Contains(id, "=") {
			id = fmt.Sprintf("list=%s", id)
		}
		d.SetId(id)
		return search(ctx, d, m)
	}
}
