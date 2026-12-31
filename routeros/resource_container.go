package routeros

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/terraform-routeros/terraform-provider-routeros/internal/customdiff"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/retry"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

/*
  {
    ".id": "*3",
    "arch": "amd64",
    "interface": "veth1",
    "mounts": "",
    "name": "76e7fc0c-e2c0-4b8c-b3b0-4c985c496a90",
    "os": "linux",
    "repo": "registry-1.docker.io/adguard/adguardhome:latest",
    "root-dir": "sata4-part1/docker/adg",
    "status": "stopped",
    "workdir": "/opt/adguardhome/work"
  }
*/

// https://help.mikrotik.com/docs/display/ROS/Container#Container-Properties
func ResourceContainer() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/container"),
		MetaId:           PropId(Id),
		MetaSkipFields: PropSkipFields("running", "starting", "stopped", "passed_devs", "stopping", "extracting", "config_json", "starting_with_healthcheck", "deleting", "downloading/extracting",
			"dynamic", "healthy", "unhealthy",
			// Read-only values that are not exposed. env_current can hold secrets.
			"env_current", "image_labels", "default_dns", "default_entrypoint", "default_cmd", "default_shell", "default_stop_signal",
			"default_workdir", "default_user", "swap_current", "cpu_usage", "container_size", "data_size", "layers",
			"default_healthcheck_cmd", "default_healthcheck_interval", "default_healthcheck_timeout", "default_healthcheck_start_period",
			"default_healthcheck_start_interval", "default_healthcheck_retries",
			// See containerInputs and setContainerInputs.
			"mounts", "mountlists", "envlist", "envlists", "cmd_args", "entrypoint_args", "env", "env_wo", "env_wo_version", "hosts", "labels", "repull_triggers"),

		"arch": {
			Type:         schema.TypeString,
			Computed:     true,
			ComputedWhen: []string{"repull_triggers"},
			Description:  "The architecture of the container image",
		},
		"auto_restart_interval": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Specify an interval at which Container will be restarted on Container failure.",
			Deprecated:       "The RouterOS 7.25 reference does not have this property any more. Use restart_policy, restart_max_count and restart_interval instead.",
			DiffSuppressFunc: TimeEqual,
		},
		"check_certificate": {
			Type:             schema.TypeBool,
			Optional:         true,
			Description:      "Enables trust chain validation from local certificate store.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"check_update_result": {
			Type:         schema.TypeString,
			Computed:     true,
			ComputedWhen: []string{"repull_triggers"},
			Description:  "Result of the last `/container/check-update`: `none`, `checking`, `up-to-date` or `update-available`. RouterOS reports it from version 7.26. The provider does not start the check.",
		},
		"cmd": {
			Type:             schema.TypeString,
			Optional:         true,
			ConflictsWith:    []string{"cmd_args"},
			DiffSuppressFunc: replacedBy("cmd_args"),
			Description:      "The main purpose of a CMD is to provide defaults for an executing container. These defaults can include an executable, or they can omit the executable, in which case you must specify an ENTRYPOINT instruction as well. RouterOS splits the text at spaces. For arguments with spaces, use `cmd_args`.",
		},
		"cmd_args": argumentsProperty("cmd", "Arguments for the entrypoint, or the command to run."),
		KeyComment: PropCommentRw,
		"cpu_list": {
			Type:             schema.TypeSet,
			Optional:         true,
			Elem:             &schema.Schema{Type: schema.TypeString},
			DiffSuppressFunc: notConfigured,
			Description:      "CPU cores the container may run on.",
		},
		"devices": {
			Type:        schema.TypeSet,
			Optional:    true,
			Description: "Passes through physical device to the container.",
			Elem: &schema.Schema{
				Type: schema.TypeString,
			},
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"dns": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Set custom DNS servers",
		},
		"domain_name": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Container NIS domain name",
		},
		"entrypoint": {
			Type:             schema.TypeString,
			Optional:         true,
			ConflictsWith:    []string{"entrypoint_args"},
			DiffSuppressFunc: replacedBy("entrypoint_args"),
			Description:      "An ENTRYPOINT allows to specify executable to run when starting container. Example: /bin/sh. RouterOS splits the text at spaces. For arguments with spaces, use `entrypoint_args`.",
		},
		"entrypoint_args": argumentsProperty("entrypoint", "Executable that runs when the container starts, and its arguments."),
		"env":             envProperty(),
		"env_wo": {
			Type:          schema.TypeString,
			Optional:      true,
			Sensitive:     true,
			WriteOnly:     true,
			ConflictsWith: []string{"env"},
			RequiredWith:  []string{"env_wo_version"},
			ValidateFunc:  validateEnvWo,
			Description: "Environment variables set directly on the container that hold secrets, in the form " +
				"`KEY=value,KEY2=value2`. A value cannot contain a comma. The attribute replaces all variables of the container, " +
				"and removing it removes them. This is a write-only attribute (not stored in plan or state); increment " +
				"`env_wo_version` to update it.",
		},
		"env_wo_version": envWoVersionProperty(),
		"envlists": {
			Type:             schema.TypeSet,
			Optional:         true,
			Elem:             &schema.Schema{Type: schema.TypeString, ValidateFunc: validateListItem},
			ConflictsWith:    []string{"envlist"},
			DiffSuppressFunc: notConfigured,
			Description:      "Lists of environment variables (`routeros_container_envs`) to use in the container. To remove all of them, set `[]`.",
		},
		"envlist": {
			Type:             schema.TypeString,
			Optional:         true,
			ConflictsWith:    []string{"envlists"},
			DiffSuppressFunc: formerName("envlists"),
			Deprecated:       "A container can use several lists since RouterOS 7.20. Use envlists instead.",
			Description:      "Former name of `envlists`. " + formerNameImport,
		},
		"file": {
			Type:         schema.TypeString,
			Optional:     true,
			Description:  "container *tar.gz tarball if the container is imported from a file",
			ExactlyOneOf: []string{"file", "remote_image"},
		},
		"healthcheck_cmd": {
			Type:             schema.TypeString,
			Optional:         true,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
			Description:      "Command that checks the application in the container. Exit code 0 means healthy. Without it, RouterOS uses the health check of the image.",
		},
		"healthcheck_interval": healthcheckTime("Time between health checks."),
		"healthcheck_retries": {
			Type:             schema.TypeInt,
			Optional:         true,
			ValidateFunc:     validation.IntAtLeast(0),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
			Description:      "Failed checks in a row before the container is unhealthy.",
		},
		"healthcheck_start_interval": healthcheckTime("Time between checks during the start period."),
		"healthcheck_start_period":   healthcheckTime("Time after the start during which failed checks do not count."),
		"healthcheck_status": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Result of the last health check and the output of its command.",
		},
		"healthcheck_timeout": healthcheckTime("A check that takes longer counts as failed."),
		"hostname": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Container host name",
		},
		"hosts": pairsProperty("Addresses by host name for the hosts file of the container. To remove all of them, set `{}`.", false),
		"ignore_remote_image_change": {
			Type:             schema.TypeBool,
			Optional:         true,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
			Description:      "The RouterOS setting `ignore-remote-image-change`, which the RouterOS manual does not explain.",
		},
		"image_id": {
			Type:         schema.TypeString,
			Computed:     true,
			ComputedWhen: []string{"repull_triggers"},
			Description:  "Identifier of the image.",
		},
		"interface": {
			Type:        schema.TypeString,
			Required:    true,
			Description: "veth interface to be used with the container",
		},
		"labels": pairsProperty("Labels of the container. Requires RouterOS 7.26 or later. To remove all of them, set `{}`.", false),
		"layer_dir": {
			Type:             schema.TypeString,
			Optional:         true,
			DiffSuppressFunc: containerPathEqual,
			Description:      "Directory for image layers that containers can share.",
		},
		"logging": {
			Type:        schema.TypeBool,
			Optional:    true,
			Description: "if set to yes, all container-generated output will be shown in the RouterOS log",
		},
		"memory_high": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "RAM usage limit in bytes for a specific container (string value).",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"memory_current": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Memory the container uses now.",
		},
		"memory_max": {
			Type:             schema.TypeString,
			Optional:         true,
			DiffSuppressFunc: containerBytesEqual,
			Description:      "Hard memory limit, for example `512M`. A container that exceeds it is killed. If `routeros_container_config` also has a limit, the lower one applies.",
		},
		"mount": {
			Type:             schema.TypeString,
			Optional:         true,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
			Description:      "Mounts set directly on the container, passed on as they are, so write them in the form RouterOS prints. `routeros_container_mounts` with `mountlists` has an attribute for each part.",
		},
		"mountlists": {
			Type:             schema.TypeSet,
			Optional:         true,
			Elem:             &schema.Schema{Type: schema.TypeString, ValidateFunc: validateListItem},
			ConflictsWith:    []string{"mounts"},
			DiffSuppressFunc: notConfigured,
			Description:      "Lists of mounts (`list` of `routeros_container_mounts`) to use in the container. To remove all of them, set `[]`.",
		},
		"mounts": {
			Type:             schema.TypeSet,
			Optional:         true,
			Elem:             &schema.Schema{Type: schema.TypeString},
			ConflictsWith:    []string{"mountlists"},
			DiffSuppressFunc: formerName("mountlists"),
			Deprecated:       "RouterOS 7.21 replaced the names of mounts with lists. Use mountlists instead.",
			Description:      "Former name of `mountlists`. " + formerNameImport,
		},
		"name": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Assign a name to the container",
		},
		"os": {
			Type:         schema.TypeString,
			Computed:     true,
			ComputedWhen: []string{"repull_triggers"},
			Description:  "The OS of the container image",
		},
		"privileged": {
			Type:             schema.TypeBool,
			Optional:         true,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
			Description:      "Run the container in privileged mode.",
		},
		"remote_image": {
			Type:         schema.TypeString,
			Optional:     true,
			ForceNew:     true,
			Description:  "The container image name to be installed if an external registry is used (configured under /container/config set registry-url=...)",
			ExactlyOneOf: []string{"file", "remote_image"},
			DiffSuppressFunc: func(k, old, new string, d *schema.ResourceData) bool {
				if old == "" {
					return false
				}

				if AlwaysPresentNotUserProvided(k, old, new, d) {
					return true
				}

				// ~ remote_image = "traefik/whoami:latest" -> "traefik/whoami" # forces replacement
				if sameImage(old, new) {
					return true
				}

				// The state has the image without its registry, and the configuration with it.
				tag := d.Get("tag").(string)
				return tag != "" && hasRegistry(new) && sameImage(new, tag)
			},
		},
		"repull_triggers": {
			Type:         schema.TypeMap,
			Optional:     true,
			Elem:         &schema.Schema{Type: schema.TypeString},
			RequiredWith: []string{"remote_image"},
			Description: "Any values. When one of them changes or is added to an existing container, the provider stops the " +
				"container, downloads and extracts `remote_image` again (`/container/repull`), and starts the container if " +
				"`running` is true. If that fails, the apply fails and the next one tries again. The download counts towards " +
				"the `update` timeout. Removing the map does nothing.",
		},
		"restart_count": {
			Type:        schema.TypeInt,
			Computed:    true,
			Description: "Number of restarts done by `restart_policy`.",
		},
		"restart_interval": {
			Type:             schema.TypeString,
			Optional:         true,
			ValidateFunc:     ValidationTime,
			DiffSuppressFunc: TimeEqual,
			Description:      "Time frame for `restart_max_count`.",
		},
		"restart_max_count": {
			Type:             schema.TypeInt,
			Optional:         true,
			ValidateFunc:     validation.IntAtLeast(0),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
			Description:      "Maximum number of restart attempts within `restart_interval`.",
		},
		"restart_policy": {
			Type:             schema.TypeString,
			Optional:         true,
			ValidateFunc:     validation.StringInSlice([]string{"no", "on-failure", "always"}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
			Description:      "When the router restarts the container: `no`, `on-failure` (it exits with a code other than zero) or `always`.",
		},
		"root_dir": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Used to save container store outside main memory",
			DiffSuppressFunc: containerPathEqual,
		},
		"running": {
			Type:        schema.TypeBool,
			Optional:    true,
			Description: "Container state.",
			Default:     true,
		},
		"shell": {
			Type:             schema.TypeString,
			Optional:         true,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
			Description:      "Shell used to run commands in the container, instead of the one of the image.",
		},
		"shm_size": {
			Type:             schema.TypeString,
			Optional:         true,
			DiffSuppressFunc: containerBytesEqual,
			Description:      "Size of the shared memory file system `/dev/shm`, for example `128M`.",
		},
		"start_on_boot": {
			Type:        schema.TypeBool,
			Optional:    true,
			Description: "Start the container on boot",
		},
		"status": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "The status of the container",
		},
		"stop_on_unhealthy": {
			Type:             schema.TypeBool,
			Optional:         true,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
			Description:      "Stop the container when the health check fails.",
		},
		"stop_signal": {
			Type:        schema.TypeString,
			Optional:    true,
			Default:     "15-SIGTERM",
			Description: "Signal to stop the container.",
		},
		"stop_time": {
			Type:             schema.TypeString,
			Optional:         true,
			ValidateFunc:     ValidationTime,
			DiffSuppressFunc: TimeEqual,
			Description:      "Time limit for the container to stop gracefully.",
		},
		"swap_max": {
			Type:             schema.TypeString,
			Optional:         true,
			DiffSuppressFunc: containerBytesEqual,
			Description:      "Swap limit. If `routeros_container_config` also has a limit, the lower one applies. The router needs swap space.",
		},
		"tag": {
			Type:         schema.TypeString,
			Computed:     true,
			ComputedWhen: []string{"repull_triggers"},
			Description:  "The tag of the container image",
		},
		"tmpfs": {
			Type:             schema.TypeSet,
			Optional:         true,
			Elem:             &schema.Schema{Type: schema.TypeString},
			DiffSuppressFunc: sameTmpfs,
			Description:      "Temporary file systems in the container, as `directory:size:mode`, for example `/tmp:64M:01777`. The size is in bytes or has one of the units K, M, G and T. Write the mode with a leading zero: RouterOS takes `1777` for a decimal number, which is another mode. Without a mode, RouterOS 7.25 and 7.26 set a wrong one (`03361`). A size or a mode that you leave out is not compared: the router keeps the one that it has. Do not use `size@directory`: RouterOS takes all of it as the name of a directory without a size limit, and the container gets no temporary file system at the wanted one.",
		},
		"user": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Sets the username used",
		},
		"workdir": {
			Type:        schema.TypeString,
			Optional:    true,
			Computed:    true,
			Description: "The working directory for cmd entrypoint",
		},
	}

	// Every update stops the container, and starts it again if it runs.
	var settings []string
	for name, field := range resSchema {
		if (field.Optional || field.Required) && !field.WriteOnly && name != MetaId && name != MetaResourcePath {
			settings = append(settings, name)
		}
	}
	for _, name := range []string{"healthcheck_status", "memory_current", "restart_count", "status"} {
		resSchema[name].ComputedWhen = settings
	}

	resRead := func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		metadata := GetMetadata(resSchema)

		res, err := ReadItems(&ItemId{metadata.IdType, d.Id()}, metadata.Path, m.(Client))
		if err != nil {
			ColorizedDebug(ctx, fmt.Sprintf(ErrorMsgGet, err))
			return diag.FromErr(err)
		}

		// Resource not found.
		if len(*res) == 0 {
			d.SetId("")
			return nil
		}

		item := (*res)[0]
		d.SetId(item.GetID(metadata.IdType))
		image := d.Get("remote_image").(string)

		diags := MikrotikResourceDataToTerraform(item, resSchema, d)
		if diags.HasError() {
			return diags
		}

		setContainerInputs(item, d)

		// The `running` field is excluded from the default read (MetaSkipFields), so the state is
		// synchronized here. RouterOS returns the container state in the `running` field ("true"/"false"),
		// older versions returned a `status` field instead.
		running := item["status"] == "running"
		if v, ok := item["running"]; ok {
			running = BoolFromMikrotikJSON(v)
		}
		if err := d.Set("running", running || healthChecked(item) || BoolFromMikrotikJSON(item["starting-with-healthcheck"])); err != nil {
			return diag.FromErr(err)
		}

		tag, ok := d.Get("tag").(string)
		if ok && tag != "" {
			// Get Registry URL.
			res, err := ReadItems(nil, "/container/config", m.(Client))
			if err != nil {
				ColorizedDebug(ctx, fmt.Sprintf(ErrorMsgPut, err))
				return diag.FromErr(err)
			}

			if len(*res) == 0 {
				return diag.Diagnostics{
					diag.Diagnostic{
						Severity: diag.Error,
						Summary:  "Failed to retrieve the URL of the container registry, the response is empty",
					},
				}
			}

			registryUrl, ok := (*res)[0]["registry-url"]
			if !ok {
				// Key name for an unspecified registry.
				registryUrl, ok = (*res)[0]["assumed-registry-url"]
				if !ok {
					return diag.Diagnostics{
						diag.Diagnostic{
							Severity: diag.Error,
							Summary:  "The `registry-url` was not found in the response",
						},
					}
				}
			}

			// A refresh stores the name without the registry of /container/config. A name of another registry stays complete, so
			// that the plan shows a new registry. The name of the configuration stays if it means the same image.
			withPath, name := localImage(tag, registryUrl)
			if image == "" || !sameImage(image, name) && !sameImage(image, withPath) {
				image = name
			}
			if err := d.Set("remote_image", image); err != nil {
				return diag.FromErr(err)
			}
		}

		return nil
	}

	resCreate := func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		if diags := checkEnvWo(d); diags.HasError() {
			return diags
		}

		// Run DefaultCreate.
		diags := ResourceCreate(ctx, resSchema, d, newContainerClient(d, m))
		if diags.HasError() {
			return diags
		}

		if d.Get("running").(bool) {
			if diags := startContainer(ctx, resSchema, d, m, d.Timeout(schema.TimeoutCreate)); diags.HasError() {
				return diags
			}
		}

		return resRead(ctx, d, m)
	}

	resUpdate := func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		if diags := checkEnvWo(d); diags.HasError() {
			d.Partial(true)
			return diags
		}

		startTimeout := max(d.Timeout(schema.TimeoutCreate), d.Timeout(schema.TimeoutUpdate))
		const triggers = "repull_triggers"
		previous, wanted := d.GetChange(triggers)
		repull := d.HasChange(triggers) && len(wanted.(map[string]interface{})) != 0
		// A reset of removed attributes can have the values that the state already has, so it is no change of d.
		resets, _ := ctx.Value(updateResetKey{}).(MikrotikItem)
		onlyTriggers := d.HasChange(triggers) && !d.HasChangesExcept(triggers) && len(resets) == 0
		if onlyTriggers && !repull {
			keepFormerNames(d)
			return resRead(ctx, d, m)
		}
		if repull {
			// The state gets the new triggers after the download, so that a failed one is planned again.
			if err := d.Set(triggers, previous); err != nil {
				return diag.FromErr(err)
			}
		}

		if diags := stopContainer(ctx, resSchema, d, m, d.Timeout(schema.TimeoutUpdate)); diags.HasError() {
			keepEnvPlanned(d, false)
			return diags
		}

		if !onlyTriggers {
			// Run DefaultUpdate.
			client := newContainerClient(d, m)
			diags := ResourceUpdate(ctx, resSchema, d, client)
			if diags.HasError() {
				keepEnvPlanned(d, client.envSent)
				return diags
			}
		}
		keepFormerNames(d)

		start := d.Get("running").(bool)
		if repull {
			state, untouched, err := repullContainer(ctx, resSchema, d, m)
			if err != nil {
				diags := diag.FromErr(err)
				if untouched && start {
					// The container still has its image, and it was only stopped for the download.
					diags = append(diags, startContainer(ctx, resSchema, d, m, startTimeout)...)
				}
				return diags
			}
			if err := d.Set(triggers, wanted); err != nil {
				return diag.FromErr(err)
			}
			// RouterOS can start the container by itself after a repull.
			if state == "running" {
				if !start {
					if diags := stopContainer(ctx, resSchema, d, m, d.Timeout(schema.TimeoutUpdate)); diags.HasError() {
						return diags
					}
				}
				start = false
			}
		}

		if start {
			if diags := startContainer(ctx, resSchema, d, m, startTimeout); diags.HasError() {
				return diags
			}
		}

		return resRead(ctx, d, m)
	}

	resDelete := func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		// Stop container
		if diags := stopContainer(ctx, resSchema, d, m, d.Timeout(schema.TimeoutDelete)); diags.HasError() {
			return diags
		}

		// Run DefaultDelete.
		return ResourceDelete(ctx, resSchema, d, m)
	}

	return protectWifi7Inputs(&schema.Resource{
		CreateContext: resCreate,
		ReadContext:   resRead,
		UpdateContext: resUpdate,
		DeleteContext: resDelete,

		CustomizeDiff: customdiff.All(require726CustomizeDiff("labels"), containerArgumentsCustomizeDiff),

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		Schema: resSchema,

		Timeouts: &schema.ResourceTimeout{
			Create: schema.DefaultTimeout(10 * time.Minute),
			Update: schema.DefaultTimeout(20 * time.Minute),
			Delete: schema.DefaultTimeout(1 * time.Minute),
		},
	}, containerAddedFields)
}

// samePath compares paths as RouterOS does here: it adds a missing slash at the start and removes one at the end.
func samePath(a, b string) bool {
	return strings.Trim(a, "/") == strings.Trim(b, "/")
}

func pathEqual(_, old, new string, _ *schema.ResourceData) bool {
	return (old == "") == (new == "") && samePath(old, new)
}

func containerPathEqual(k, old, new string, d *schema.ResourceData) bool {
	return AlwaysPresentNotUserProvided(k, old, new, d) || pathEqual(k, old, new, d)
}

func trimScheme(name string) string {
	if _, rest, ok := strings.Cut(name, "://"); ok {
		name = rest
	}
	return strings.TrimSuffix(name, "/")
}

// hasRegistry says that an image name starts with a registry, as in ghcr.io/user/image or 192.0.2.1:5000/image.
func hasRegistry(image string) bool {
	first, _, ok := strings.Cut(trimScheme(image), "/")
	return ok && (strings.ContainsAny(first, ".:") || first == "localhost")
}

// dockerHub replaces the short name of the Docker Hub, for which RouterOS reports the full one.
func dockerHub(image string) string {
	if rest, ok := strings.CutPrefix(image, "docker.io/"); ok {
		return "registry-1.docker.io/" + rest
	}
	return image
}

// sameImage compares two names. The default version of an image is `latest`.
func sameImage(a, b string) bool {
	complete := func(image string) string {
		image = trimScheme(image)
		if !strings.ContainsAny(image[strings.LastIndex(image, "/")+1:], ":@") {
			image += ":latest"
		}
		return dockerHub(image)
	}
	return complete(a) == complete(b)
}

// localImage removes the registry of /container/config from the full name of an image. The second name is also without the
// path in the URL of the registry. It is not known whether RouterOS reports that path.
func localImage(tag, registry string) (withPath, name string) {
	host, path, _ := strings.Cut(trimScheme(registry), "/")
	tag = dockerHub(tag)
	if name, ok := strings.CutPrefix(tag, dockerHub(host+"/")); ok {
		return name, strings.TrimPrefix(name, path+"/")
	}
	return tag, tag
}

// healthChecked says that a container with a health check runs. RouterOS reports the result of the check instead of `running`.
// An unhealthy container goes on running, unless stop_on_unhealthy is set. Then RouterOS reports it as stopped.
func healthChecked(item MikrotikItem) bool {
	return BoolFromMikrotikJSON(item["healthy"]) || BoolFromMikrotikJSON(item["unhealthy"])
}

func containerState(item MikrotikItem) string {
	switch {
	case BoolFromMikrotikJSON(item["download/extract failed"]):
		return "download/extract failed"
	case BoolFromMikrotikJSON(item["deleting"]):
		return "deleting"
	case BoolFromMikrotikJSON(item["stopping"]):
		return "stopping"
	case BoolFromMikrotikJSON(item["starting-with-healthcheck"]):
		return "starting-with-healthcheck"
	case BoolFromMikrotikJSON(item["starting"]):
		return "starting"
	case BoolFromMikrotikJSON(item["downloading/extracting"]):
		return "downloading/extracting"
	case BoolFromMikrotikJSON(item["extracting"]):
		return "extracting"
	case BoolFromMikrotikJSON(item["running"]), healthChecked(item):
		return "running"
	case BoolFromMikrotikJSON(item["stopped"]):
		return "stopped"
	case item["status"] != "":
		return item["status"]
	default:
		return ""
	}
}

func containerStateRefresh(s map[string]*schema.Schema, d *schema.ResourceData, m interface{}) retry.StateRefreshFunc {
	return func() (interface{}, string, error) {
		metadata := GetMetadata(s)

		res, err := ReadItems(&ItemId{metadata.IdType, d.Id()}, metadata.Path, m.(Client))
		if err != nil {
			return nil, "", err
		}
		if res == nil || len(*res) == 0 {
			return nil, "", fmt.Errorf("container instance (%s) not found", d.Id())
		}

		return res, containerState((*res)[0]), nil
	}
}

// containerPulling are the states of a container whose image is not there yet.
var containerPulling = []string{"pulling", "extracting", "downloading/extracting"}

func startContainer(ctx context.Context, s map[string]*schema.Schema, d *schema.ResourceData, m interface{}, timeout time.Duration) diag.Diagnostics {
	pullStateConf := &retry.StateChangeConf{
		Pending: containerPulling,
		Target:  []string{"stopped"},
		Refresh: containerStateRefresh(s, d, m),
		Timeout: timeout,
	}
	_, err := pullStateConf.WaitForStateContext(ctx)
	if err != nil {
		err = fmt.Errorf("error waiting for container instance (%s) to be pulled: %s", d.Id(), err)
		return diag.FromErr(err)
	}

	item := MikrotikItem{".id": d.Id()}

	// Start container
	var resUrl = &URL{
		Path: s[MetaResourcePath].Default.(string),
	}
	if m.(Client).GetTransport() == TransportREST {
		resUrl.Path += "/start"
	}

	err = m.(Client).SendRequest(crudStart, resUrl, item, nil)
	if err != nil {
		return diag.FromErr(err)
	}

	startStateConf := &retry.StateChangeConf{
		Pending: []string{"stopped", "starting", "starting-with-healthcheck"},
		Target:  []string{"running"},
		Refresh: containerStateRefresh(s, d, m),
		Timeout: timeout,
	}
	_, err = startStateConf.WaitForStateContext(ctx)
	if err != nil {
		err = fmt.Errorf("error waiting for container instance (%s) to be started: %s", d.Id(), err)
		return diag.FromErr(err)
	}

	return nil
}

// stopContainer first waits for a download that has not ended, at most for the time of pullTimeout. Nothing runs until then.
func stopContainer(ctx context.Context, s map[string]*schema.Schema, d *schema.ResourceData, m interface{}, pullTimeout time.Duration) diag.Diagnostics {
	metadata := GetMetadata(s)

	res, err := ReadItems(&ItemId{metadata.IdType, d.Id()}, metadata.Path, m.(Client))
	if err != nil {
		return diag.FromErr(err)
	}
	if res == nil || len(*res) == 0 {
		return nil
	}
	state := containerState((*res)[0])
	if slices.Contains(containerPulling, state) {
		pullStateConf := &retry.StateChangeConf{
			Pending: containerPulling,
			Target:  []string{"stopped", "running", "starting", "starting-with-healthcheck", "stopping"},
			Refresh: containerStateRefresh(s, d, m),
			Timeout: pullTimeout,
		}
		pulled, err := pullStateConf.WaitForStateContext(ctx)
		if err != nil {
			return diag.FromErr(fmt.Errorf("error waiting for container instance (%s) to be pulled: %w", d.Id(), err))
		}
		state = containerState((*pulled.(*[]MikrotikItem))[0])
	}
	switch state {
	// After a failed download nothing runs, and the container never gets the stopped state.
	case "stopped", "download/extract failed":
		return nil
	}

	item := MikrotikItem{".id": d.Id()}

	var resUrl = &URL{
		Path: s[MetaResourcePath].Default.(string),
	}
	if m.(Client).GetTransport() == TransportREST {
		resUrl.Path += "/stop"
	}

	err = m.(Client).SendRequest(crudStop, resUrl, item, nil)
	if err != nil {
		return diag.FromErr(err)
	}

	stopStateConf := &retry.StateChangeConf{
		Pending: []string{"running", "starting", "starting-with-healthcheck", "stopping"},
		Target:  []string{"stopped"},
		Refresh: containerStateRefresh(s, d, m),
		Timeout: d.Timeout(schema.TimeoutDelete),
	}
	_, err = stopStateConf.WaitForStateContext(ctx)
	if err != nil {
		err = fmt.Errorf("error waiting for container instance (%s) to be stopped: %s", d.Id(), err)
		return diag.FromErr(err)
	}
	return nil
}
