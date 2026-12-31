package routeros

import (
	"context"
	"strings"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

func DatasourceFiles() *schema.Resource {
	return &schema.Resource{
		ReadContext: datasourceFilesRead,
		Schema: map[string]*schema.Schema{
			MetaResourcePath: PropResourcePath("/file"),
			MetaId:           PropId(Id),

			KeyFilter: PropFilterRw,
			"include_contents": {
				Type:     schema.TypeBool,
				Optional: true,
				Default:  true,
				Description: "Whether to read the contents of the files. The state holds them in plain text, although Terraform " +
					"hides them in its output. With `false`, the provider does not request them from the router and `contents` is " +
					"empty.",
			},
			"files": {
				Type:     schema.TypeList,
				Computed: true,
				// Terraform core sees this Computed-only list as one attribute and
				// hides it only by this flag; the nested flag on contents keeps
				// contents in the log redaction set.
				Sensitive: true,
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"id": {
							Type:     schema.TypeString,
							Computed: true,
						},
						"contents": {
							Type:      schema.TypeString,
							Sensitive: true,
							Computed:  true,
						},
						"creation_time": {
							Type:     schema.TypeString,
							Computed: true,
						},
						"last_modified": {
							Type:     schema.TypeString,
							Computed: true,
						},
						"name": {
							Type:     schema.TypeString,
							Computed: true,
						},
						"package_architecture": {
							Type:     schema.TypeString,
							Computed: true,
						},
						"package_built_time": {
							Type:     schema.TypeString,
							Computed: true,
						},
						"package_name": {
							Type:     schema.TypeString,
							Computed: true,
						},
						"package_version": {
							Type:     schema.TypeString,
							Computed: true,
						},
						"size": {
							Type:     schema.TypeInt,
							Computed: true,
						},
						"type": {
							Type:     schema.TypeString,
							Computed: true,
						},
					},
				},
			},
		},
	}
}

func datasourceFilesRead(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
	s := DatasourceFiles().Schema
	path := s[MetaResourcePath].Default.(string)

	// Without a list of properties RouterOS adds the contents of small files.
	var proplist []string
	if !d.Get("include_contents").(bool) {
		proplist = strings.Split(fileProperties, ",")
	}

	res, err := ReadItemsFilteredWithProplist(buildReadFilter(d.Get(KeyFilter).(map[string]interface{})), proplist, path, m.(Client))
	if err != nil {
		return diag.FromErr(err)
	}
	if proplist != nil {
		// MikroTik's API documentation says that a reply can have more properties than requested.
		for _, item := range *res {
			delete(item, keyFileContents)
		}
	}

	return MikrotikResourceDataToTerraformDatasource(res, "files", s, d)
}
