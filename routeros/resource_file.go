package routeros

import (
	"context"
	"fmt"
	"strings"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

const (
	keyFileContents          = "contents"
	keyFileContentsWo        = "contents_wo"
	keyFileContentsWoVersion = "contents_wo_version"

	// RouterOS does not create a file with longer contents: https://manual.mikrotik.com/docs/cli-reference/file/
	maxFileContents = 61439

	// Every property in the schema except the contents.
	fileProperties = ".id,name,type,size,creation-time,last-modified," +
		"package-architecture,package-built-time,package-name,package-version"
)

// https://manual.mikrotik.com/docs/system-information-and-utilities/files/
func ResourceFile() *schema.Resource {
	contentsWoVersion := PropWriteOnlyVersion(keyFileContentsWo)
	contentsWoVersion.RequiredWith = []string{keyFileContentsWo}
	// The SDK leaves 0 in state when the argument is removed, so 0 has to mean that there is no version.
	contentsWoVersion.ValidateFunc = validation.IntAtLeast(1)
	contentsWoVersion.Description += " The first version is 1 or higher."

	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/file"),
		MetaId:           PropId(Id),
		// RouterOS has only `contents`. The create and update functions put the write-only value there.
		MetaSkipFields: PropSkipFields(keyFileContentsWo, keyFileContentsWoVersion),

		// A change of `contents` replaces the file, see CustomizeDiff.
		keyFileContents: {
			Type:          schema.TypeString,
			Sensitive:     true,
			Optional:      true,
			ConflictsWith: []string{keyFileContentsWo},
			ValidateFunc:  validateFileContents,
			// It suppresses nothing. A new file without contents gets them from the create function then: "" in state says
			// that the file holds no secret, and null that it can hold one.
			DiffSuppressFunc: func(_, _, _ string, _ *schema.ResourceData) bool { return false },
			Description: "The actual content of the file, up to 61439 bytes. The value is stored in state; " +
				"use `contents_wo` for a file that holds a secret.",
		},
		// Read has no configuration. The version in state tells it that the contents are a secret.
		keyFileContentsWo: {
			Type:          schema.TypeString,
			Sensitive:     true,
			WriteOnly:     true,
			Optional:      true,
			ConflictsWith: []string{keyFileContents},
			RequiredWith:  []string{keyFileContentsWoVersion},
			ValidateFunc:  validateFileContents,
			Description: "The actual content of the file, up to 61439 bytes, for a file that holds a secret. This is a " +
				"write-only attribute (not stored in plan or state); increment `contents_wo_version` to write the file again.",
		},
		keyFileContentsWoVersion: contentsWoVersion,
		"creation_time": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "A time when the file was created",
		},
		"last_modified": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "A time when the file was modified",
		},
		KeyName: PropName("Name of the file"),
		"package_architecture": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Architecture that package is built for. Applies only to RouterOS \".npk\" files",
		},
		"package_built_time": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "A time when the package was built. Applies only to RouterOS \".npk\" files",
		},
		"package_name": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Name of the installable package. Applies only to RouterOS \".npk\" files",
		},
		"package_version": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "A version of the installable package. Applies only to RouterOS \".npk\" files",
		},
		"size": {
			Type:        schema.TypeInt,
			Computed:    true,
			Description: "File size in bytes",
		},
		"type": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Type of the file. For folders, the file type is the directory",
		},
	}

	return &schema.Resource{
		CreateContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			if diags := checkFileContents(d); diags.HasError() {
				return diags
			}

			secret := rawConfigAttr(d.GetRawConfig(), keyFileContentsWo)
			if secret.IsNull() {
				if err := fileWithoutContents(d); err != nil {
					return diag.FromErr(err)
				}
				return ResourceCreate(ctx, resSchema, d, m)
			}

			item, _ := TerraformResourceDataToMikrotik(resSchema, d)
			item[keyFileContents] = secret.AsString()

			id, diags := fileCommand("/file/add", item, m)
			if diags.HasError() {
				return diags
			}
			d.SetId(id)

			return fileReadAfterWrite(resSchema, d, m)
		},
		ReadContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			// The contents are read only for a file whose state already holds them. State without them can belong to a
			// file with a secret: `contents_wo` is in use, or the file was just imported.
			if !rawConfigAttr(d.GetRawState(), keyFileContents).IsNull() && d.Get(keyFileContentsWoVersion) == 0 {
				return ResourceRead(ctx, resSchema, d, m)
			}

			file, err := fileFind(&ItemId{Id, d.Id()}, m.(Client))
			if err != nil {
				ColorizedDebug(ctx, fmt.Sprintf(ErrorMsgGet, err))
				return diag.FromErr(err)
			}
			if file == nil {
				d.SetId("")
				return nil
			}

			return fileToState(file, resSchema, d)
		},
		UpdateContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			if diags := checkFileContents(d); diags.HasError() {
				d.Partial(true)
				return diags
			}

			item, _ := TerraformResourceDataToMikrotik(resSchema, d)
			item[".id"] = d.Id()
			if !d.HasChange(KeyName) {
				delete(item, KeyName)
			}

			secret := rawConfigAttr(d.GetRawConfig(), keyFileContentsWo)
			switch {
			case !secret.IsNull() && d.HasChange(keyFileContentsWoVersion):
				item[keyFileContents] = secret.AsString()
			case !secret.IsNull():
				delete(item, keyFileContents)
			case d.HasChange(keyFileContentsWoVersion) && rawConfigAttr(d.GetRawConfig(), keyFileContents).IsNull():
				// The configuration declares no contents any more. Do not leave the secret on the router.
				item[keyFileContents] = ""
			}

			if _, diags := fileCommand("/file/set", item, m); diags.HasError() {
				// State keeps the old version, so that the next plan writes the file again.
				d.Partial(true)
				return diags
			}

			if secret.IsNull() && !rawConfigAttr(d.GetRawState(), keyFileContents).IsNull() {
				if err := fileWithoutContents(d); err != nil {
					return diag.FromErr(err)
				}
			}

			return fileReadAfterWrite(resSchema, d, m)
		},
		DeleteContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			file, err := fileFind(&ItemId{Id, d.Id()}, m.(Client))
			if err != nil {
				ColorizedDebug(ctx, fmt.Sprintf(ErrorMsgDelete, err))
				return diag.FromErr(err)
			}
			if file == nil {
				// We inform the user that the resource no longer exists.
				d.SetId("")
				return diag.Diagnostics{
					diag.Diagnostic{
						Severity: diag.Warning,
						Summary:  errorNoLongerExists.Error(),
					},
				}
			}

			if diags := fileDelete(ctx, file.GetID(Id), m); diags.HasError() {
				ColorizedDebug(ctx, fmt.Sprintf(ErrorMsgDelete, err))
				return diags
			}

			d.SetId("")
			return nil
		},

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema, fileProperties),
		},

		CustomizeDiff: func(_ context.Context, d *schema.ResourceDiff, _ interface{}) error {
			if d.Id() == "" {
				return nil
			}

			changed := func(key string) bool { return d.HasChange(key) || !d.NewValueKnown(key) }
			hasContents := !rawConfigAttr(d.GetRawState(), keyFileContents).IsNull()
			// The SDK sees no difference between no contents, as after an import, and empty contents.
			newContents := changed(keyFileContents) ||
				!hasContents && !rawConfigAttr(d.GetRawConfig(), keyFileContents).IsNull()
			newVersion := changed(keyFileContentsWoVersion)
			if !newContents && !newVersion {
				return nil
			}

			for _, name := range []string{"size", "last_modified"} {
				if err := d.SetNewComputed(name); err != nil {
					return err
				}
			}

			oldVersion, _ := d.GetChange(keyFileContentsWoVersion)
			switch {
			case !hasContents:
				// After an import, the file is written in place: a replacement would only remove it for a moment.
				return nil
			case newContents:
				return fileReplace(d, keyFileContents)
			case oldVersion == 0:
				// While state has contents, even empty ones, and no version, Read asks the router for the contents. If
				// the reply to an update in place were lost, state would stay like that, and Read would save the secret.
				return fileReplace(d, keyFileContentsWoVersion)
			}

			return nil
		},

		Schema: resSchema,

		// The ID of a file can contain its name.
		OtherObjectWhen: []string{KeyName},
	}
}

// fileWithoutContents saves that a file has no contents, if the configuration declares none.
func fileWithoutContents(d *schema.ResourceData) error {
	if !rawConfigAttr(d.GetRawConfig(), keyFileContents).IsNull() {
		return nil
	}

	return d.Set(keyFileContents, "")
}

// fileReplace makes the change of a key replace the file. ForceNew refuses a value that is not known yet when the old one
// is empty or 0, so the type of the file, which a new file gets again anyway, takes its place.
func fileReplace(d *schema.ResourceDiff, key string) error {
	if !d.HasChange(key) {
		key = "type"
		if err := d.SetNewComputed(key); err != nil {
			return err
		}
	}

	return d.ForceNew(key)
}

// validateFileContents counts bytes, as RouterOS does. The value can be a secret, so the error does not show it.
func validateFileContents(i interface{}, k string) (warnings []string, errors []error) {
	v, ok := i.(string)
	if !ok {
		return nil, []error{fmt.Errorf("expected type of %s to be string", k)}
	}
	if len(v) > maxFileContents {
		return nil, []error{fmt.Errorf("%s is %d bytes long, RouterOS accepts at most %d bytes", k, len(v), maxFileContents)}
	}

	return nil, nil
}

// checkFileContents checks the values that were not known in the plan.
func checkFileContents(d *schema.ResourceData) diag.Diagnostics {
	for _, name := range []string{keyFileContents, keyFileContentsWo} {
		value := rawConfigAttr(d.GetRawConfig(), name)
		if value.IsNull() || !value.IsKnown() {
			continue
		}
		if _, errs := validateFileContents(value.AsString(), name); len(errs) > 0 {
			return diag.FromErr(errs[0])
		}
	}

	return nil
}

// fileCommand runs a command that writes contents and returns the ID in the reply, if it has one. crudExecute keeps the
// request and the reply out of the log. The router can repeat an argument in an error, so the contents are removed there.
func fileCommand(path string, item MikrotikItem, m interface{}) (string, diag.Diagnostics) {
	res := MikrotikItem{}
	if err := m.(Client).SendRequest(crudExecute, &URL{Path: path}, item, &res); err != nil {
		cause := commandCause(err)
		if contents := item[keyFileContents]; contents != "" {
			cause = strings.ReplaceAll(cause, contents, "(sensitive value)")
		}
		return "", diag.Errorf("RouterOS command %s failed: %s", path, cause)
	}

	return res.GetID(Id), nil
}

// fileFind reads a file without its contents, which RouterOS adds to a print of a small file unless the request names the
// properties. It returns nil if there is no such file.
func fileFind(id *ItemId, c Client) (MikrotikItem, error) {
	proplist := ".proplist=" + fileProperties
	if c.GetTransport() == TransportAPI {
		proplist = "=" + proplist
	}

	var res []MikrotikItem
	url := &URL{Path: "/file", Query: []string{"?" + id.Type.String() + "=" + id.Value, proplist}}
	if err := c.SendRequest(crudRead, url, nil, &res); err != nil || len(res) == 0 {
		return nil, err
	}

	// The reply may have more properties than the request names:
	// https://manual.mikrotik.com/docs/developer-guides/api/
	delete(res[0], keyFileContents)

	return res[0], nil
}

// fileReadAfterWrite looks the file up by name if the ID does not find it. The reply to a create can lack the ID. The ID
// of usb1/bootstrap.sh in https://github.com/terraform-routeros/terraform-provider-routeros/issues/812 contains the name of
// the file, so a rename may change such an ID.
func fileReadAfterWrite(s map[string]*schema.Schema, d *schema.ResourceData, m interface{}) diag.Diagnostics {
	name := d.Get(KeyName).(string)
	for _, id := range []*ItemId{{Id, d.Id()}, {Name, name}} {
		if id.Value == "" {
			continue
		}

		file, err := fileFind(id, m.(Client))
		if err != nil {
			return diag.FromErr(err)
		}
		if file != nil {
			return fileToState(file, s, d)
		}
	}

	return diag.Errorf("RouterOS reported no error, but the file %q is not on the router", name)
}

// fileToState saves a file that was read without its contents.
func fileToState(file MikrotikItem, s map[string]*schema.Schema, d *schema.ResourceData) diag.Diagnostics {
	d.SetId(file.GetID(Id))

	// State from before `contents_wo` was in use can still hold the contents.
	if d.Get(keyFileContents) != "" && rawConfigAttr(d.GetRawConfig(), keyFileContents).IsNull() {
		if err := d.Set(keyFileContents, ""); err != nil {
			return diag.FromErr(err)
		}
	}

	return MikrotikResourceDataToTerraform(file, s, d)
}

func fileCreate(ctx context.Context, name, contents string, m interface{}) (id string, diags diag.Diagnostics) {
	res, err := CreateItem(ctx, MikrotikItem{"name": name, "contents": contents}, "/file", m.(Client))
	if err != nil {
		ColorizedDebug(ctx, fmt.Sprintf(ErrorMsgPut, err))
		diags = diag.FromErr(err)
		return
	}

	id = res.GetID(Id)
	if id == "" {
		diags = diag.Diagnostics{
			diag.Diagnostic{
				Severity: diag.Error,
				Summary:  "The file ID was not found in the response",
			},
		}
		return
	}

	return
}

func fileDelete(ctx context.Context, id string, m interface{}) diag.Diagnostics {
	if id == "" {
		return diag.FromErr(errEmptyId)
	}

	url := &URL{Path: "/file"}

	var data MikrotikItem

	if m.(Client).GetTransport() == TransportREST {
		url.Path += "/remove"
		data = MikrotikItem{".id": id}
	} else {
		url.Query = []string{"=.id=" + id}
	}

	if err := m.(Client).SendRequest(crudRemove, url, data, nil); err != nil {
		ColorizedDebug(ctx, fmt.Sprintf(ErrorMsgDelete, err))
		return diag.FromErr(err)
	}
	return nil
}

// fileDeleteBestEffort removes a file that RouterOS may already have removed by itself,
// such as a file it consumed on import. A file that is gone is not an error; any other
// failure is logged, because the caller has nothing left to roll back.
func fileDeleteBestEffort(ctx context.Context, id string, m interface{}) {
	diags := fileDelete(ctx, id, m)
	if diags == nil {
		return
	}

	res, err := ReadItems(&ItemId{Id, id}, "/file", m.(Client))
	if err == nil && len(*res) == 0 {
		ColorizedDebug(ctx, fmt.Sprintf("The file '%v' has already been removed by RouterOS", id))
		return
	}

	ColorizedMessage(ctx, WARN, "Temporary file deletion error, remove it from the router manually",
		map[string]interface{}{"id": id, "diags": diags})
}

// fileDeleteByNameBestEffort removes a file the caller tried to create but has no ID for:
// the device may have written it even though the create returned an error, for example
// when the response carried no ID (ROS 7.12.x) or the transport failed afterwards.
func fileDeleteByNameBestEffort(ctx context.Context, name string, m interface{}) {
	res, err := ReadItems(&ItemId{Name, name}, "/file", m.(Client))
	if err != nil {
		ColorizedMessage(ctx, WARN, "Temporary file lookup error, check the router for it and remove it manually",
			map[string]interface{}{"name": name, "error": err})
		return
	}

	for _, item := range *res {
		fileDeleteBestEffort(ctx, item.GetID(Id), m)
	}
}
