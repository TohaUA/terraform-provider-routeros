package routeros

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/go-cty/cty"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/retry"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

// containerAddedFields are only sent if the configuration has them. A value that the router reported by itself must not
// become a setting on an unrelated update.
var containerAddedFields = []string{
	"check_update_result", "cpu_list", "healthcheck_cmd", "healthcheck_interval", "healthcheck_retries",
	"healthcheck_start_interval", "healthcheck_start_period", "healthcheck_status", "healthcheck_timeout",
	"ignore_remote_image_change", "image_id", "layer_dir", "memory_current", "memory_max", "mount", "privileged",
	"restart_count", "restart_interval", "restart_max_count", "restart_policy", "shell", "shm_size", "stop_on_unhealthy",
	"stop_time", "swap_max", "tmpfs",
}

func isConfigured(d *schema.ResourceData, name string) bool {
	return !rawConfigAttr(d.GetRawConfig(), name).IsNull()
}

// notConfigured hides what the router has as long as the configuration does not set the attribute. Unlike
// AlwaysPresentNotUserProvided, it shows the removal of a single map element.
func notConfigured(k, _, _ string, d *schema.ResourceData) bool {
	name, _, _ := strings.Cut(k, ".")
	return !isConfigured(d, name)
}

// replacedBy hides the old form of an attribute once the configuration uses the new one. Removing both is a change.
func replacedBy(newer string) schema.SchemaDiffSuppressFunc {
	return func(k, old, new string, d *schema.ResourceData) bool {
		return notConfigured(k, old, new, d) && isConfigured(d, newer)
	}
}

const formerNameImport = "If you remove it after an import and before the first update of the container, the router keeps the lists."

// formerName is replacedBy for a list attribute that has a new name. An import only fills the new name, so it also hides
// the difference as long as the router has exactly the lists that the configuration names, in any order.
func formerName(newer string) schema.SchemaDiffSuppressFunc {
	return func(k, old, new string, d *schema.ResourceData) bool {
		name, _, _ := strings.Cut(k, ".")
		if !isConfigured(d, name) {
			return isConfigured(d, newer)
		}
		configured, known := configuredLists(d, name)
		former, _ := d.GetChange(name)
		current := listNames(former)
		if len(current) == 0 {
			imported, _ := d.GetChange(newer)
			current = listNames(imported)
		}
		return known && len(configured) != 0 && slices.Equal(configured, current)
	}
}

// listNames returns the sorted names of a text or a set.
func listNames(value interface{}) []string {
	var names []string
	switch value := value.(type) {
	case string:
		if value != "" {
			names = strings.Split(value, ",")
		}
	case *schema.Set:
		for _, name := range value.List() {
			names = append(names, name.(string))
		}
	}
	slices.Sort(names)
	return names
}

// configuredLists returns the sorted names that the configuration has. The planned value has none while formerName hides
// the difference.
func configuredLists(d *schema.ResourceData, name string) (names []string, known bool) {
	value := rawConfigAttr(d.GetRawConfig(), name)
	switch {
	case !value.IsWhollyKnown():
		return nil, false
	case value.IsNull():
		return nil, true
	case value.Type() == cty.String:
		return listNames(value.AsString()), true
	}
	for _, element := range value.AsValueSlice() {
		if !element.IsNull() {
			names = append(names, element.AsString())
		}
	}
	slices.Sort(names)
	return names, true
}

// sameTmpfs hides that RouterOS reports a short form such as /tmp:64M as directory:bytes:mode. Every `set` of a form without a mode
// gives the directory another one: RouterOS reads the octal mode that it has as a decimal number.
func sameTmpfs(k, old, new string, d *schema.ResourceData) bool {
	if notConfigured(k, old, new, d) {
		return true
	}
	before, _ := d.GetChange("tmpfs")
	configured, known := configuredLists(d, "tmpfs")
	current := listNames(before)
	if !known || len(configured) != len(current) {
		return false
	}
	for _, reported := range current {
		i := slices.IndexFunc(configured, func(wanted string) bool { return isTmpfs(reported, wanted) })
		if i < 0 {
			return false
		}
		configured = slices.Delete(configured, i, i+1)
	}
	return true
}

// isTmpfs says that the router reports the file system that is configured as wanted. What wanted leaves out can be anything.
func isTmpfs(reported, wanted string) bool {
	has, wants := strings.Split(reported, ":"), strings.Split(wanted, ":")
	if len(has) != 3 || len(wants) > 3 || strings.Trim(has[0], "/") != strings.Trim(wants[0], "/") {
		return false
	}
	if len(wants) > 1 && has[1] != wants[1] {
		size, err := ParseByteValues(wants[1])
		if err != nil || has[1] != strconv.FormatUint(size, 10) && (size != 0 || has[1] != "unlimited") {
			return false
		}
	}
	return len(wants) < 3 || has[2] == wants[2] || !strings.HasPrefix(wants[2], "0") && "0"+octal(wants[2]) == has[2]
}

// octal converts a decimal number, which is what RouterOS takes a mode without a leading zero for.
func octal(number string) string {
	mode, err := strconv.ParseUint(number, 10, 32)
	if err != nil {
		return ""
	}
	return strconv.FormatUint(mode, 8)
}

func argumentsProperty(text, description string) *schema.Schema {
	return &schema.Schema{
		Type:             schema.TypeList,
		Optional:         true,
		ConflictsWith:    []string{text},
		DiffSuppressFunc: replacedBy(text),
		Elem:             &schema.Schema{Type: schema.TypeString, ValidateFunc: validateArgument},
		Description: description + " Each element is one argument and can contain spaces, but not a comma or a double quote. " +
			"RouterOS splits a single element at spaces, so it must not have any. Use `" + text + "` for such text.",
	}
}

func healthcheckTime(description string) *schema.Schema {
	return &schema.Schema{
		Type: schema.TypeString, Optional: true, DiffSuppressFunc: TimeEqual,
		Description: description + " Without it, RouterOS uses the value of the image.",
	}
}

// pairsProperty is a RouterOS property of the form key=value,key=value.
func pairsProperty(description string, sensitive bool) *schema.Schema {
	return &schema.Schema{
		Type:             schema.TypeMap,
		Optional:         true,
		Sensitive:        sensitive,
		Elem:             &schema.Schema{Type: schema.TypeString},
		DiffSuppressFunc: notConfigured,
		Description:      description + " A value cannot contain a comma.",
		ValidateDiagFunc: func(value interface{}, path cty.Path) diag.Diagnostics {
			var diags diag.Diagnostics
			for key, v := range value.(map[string]interface{}) {
				text, _ := v.(string)
				if key == "" || strings.ContainsAny(key, "=,") || strings.Contains(text, ",") {
					// Without the value, which can be a secret.
					diags = append(diags, diag.Diagnostic{
						Severity: diag.Error, Summary: "Invalid element", AttributePath: path,
						Detail: fmt.Sprintf("RouterOS separates the elements with commas. The value of %q must not contain "+
							"a comma, and the key must not be empty or contain a comma or an equals sign.", key),
					})
				}
			}
			return diags
		},
	}
}

// envProperty shows its removal as a change, unlike the other pairs. Otherwise the old values would stay in the state after
// a change to env_wo.
func envProperty() *schema.Schema {
	env := pairsProperty("Environment variables set directly on the container, for values that are not secret: they are "+
		"stored in the state. Use `env_wo` for secrets. The attribute replaces all variables of the container, and removing "+
		"it removes them. Without it, the provider does not read the variables that the router has, also not in an import.", true)
	env.DiffSuppressFunc = nil
	env.ConflictsWith = []string{"env_wo"}
	return env
}

func envWoVersionProperty() *schema.Schema {
	version := PropWriteOnlyVersion("env_wo")
	version.RequiredWith = []string{"env_wo"}
	version.ValidateFunc = validation.IntAtLeast(1)
	version.Description += " The first version is 1 or higher. After a failed update of the variables, the state has -1, and " +
		"the next apply sends or removes them again."
	return version
}

// validateEnvWo does not show the value, which is a secret.
func validateEnvWo(value interface{}, name string) ([]string, []error) {
	for _, pair := range strings.Split(value.(string), ",") {
		if key, _, ok := strings.Cut(pair, "="); !ok || key == "" {
			return nil, []error{fmt.Errorf("%s must have the form KEY=value,KEY2=value2, and a value cannot contain a comma", name)}
		}
	}
	return nil, nil
}

// checkEnvWo checks a value that was not known in the plan.
func checkEnvWo(d *schema.ResourceData) diag.Diagnostics {
	if secret := rawConfigAttr(d.GetRawConfig(), "env_wo"); !secret.IsNull() {
		if _, errs := validateEnvWo(secret.AsString(), "env_wo"); len(errs) != 0 {
			return diag.FromErr(errs[0])
		}
	}
	return nil
}

// envVersionUnknown is the env_wo_version in the state after a failed update. It differs from every version and from none.
const envVersionUnknown = -1

// keepEnvPlanned makes the next plan send or remove the variables after a failed update. If they were sent, it is not
// known which ones the router has. The state must not lead a read to save those of env_wo.
func keepEnvPlanned(d *schema.ResourceData, sent bool) {
	version, _ := d.GetChange("env_wo_version")
	env, _ := d.GetChange("env")
	if sent && (isConfigured(d, "env_wo") || len(env.(map[string]interface{})) == 0) {
		version, env = envVersionUnknown, nil
	}
	_ = d.Set("env_wo_version", version)
	_ = d.Set("env", env)
}

// configuredLimits returns limits as the configuration has them. While containerBytesEqual hides a difference, the
// planned value is the text that the router printed.
func configuredLimits(d *schema.ResourceData, names ...string) MikrotikItem {
	item := MikrotikItem{}
	for _, name := range names {
		if isConfigured(d, name) {
			item[SnakeToKebab(name)] = rawConfigAttr(d.GetRawConfig(), name).AsString()
		}
	}
	return item
}

var reBinaryBytes = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)?)([KMG])iB$`)

// containerBytesEqual is BytesEqual that also knows the form 512.0MiB, in which RouterOS can print a limit.
func containerBytesEqual(k, old, new string, d *schema.ResourceData) bool {
	if BytesEqual(k, old, new, d) {
		return true
	}
	bytes := func(text string) (uint64, error) {
		parts := reBinaryBytes.FindStringSubmatch(text)
		if parts == nil {
			return ParseByteValues(text)
		}
		number, err := strconv.ParseFloat(parts[1], 64)
		return uint64(math.Round(number * float64(byteUnitMap[parts[2][0]]))), err
	}
	o, oldErr := bytes(old)
	n, newErr := bytes(new)
	return oldErr == nil && newErr == nil && o == n
}

func validateListItem(value interface{}, name string) ([]string, []error) {
	if text := value.(string); text == "" || strings.Contains(text, ",") {
		return nil, []error{fmt.Errorf("%s: a list name must not be empty or contain a comma, got %q", name, text)}
	}
	return nil, nil
}

func validateArgument(value interface{}, name string) ([]string, []error) {
	if text := value.(string); text == "" || strings.ContainsAny(text, `,"`) {
		return nil, []error{fmt.Errorf("%s: an argument must not be empty or contain a comma or a double quote, because "+
			"RouterOS separates arguments with them", name)}
	}
	return nil, nil
}

func containerArgumentsCustomizeDiff(_ context.Context, d *schema.ResourceDiff, _ interface{}) error {
	for _, name := range []string{"cmd", "entrypoint"} {
		args := rawConfigAttr(d.GetRawConfig(), name+"_args")
		if args.IsNull() || !args.IsKnown() || args.LengthInt() > 1 {
			continue
		}
		if args.LengthInt() == 0 {
			return fmt.Errorf("%[1]s_args is empty. To use the default of the image, remove both %[1]s_args and %[1]s", name)
		}
		only := args.AsValueSlice()[0]
		if only.IsKnown() && !only.IsNull() && strings.ContainsAny(only.AsString(), " \t\n'") {
			return fmt.Errorf("%s_args has a single element with spaces or quotes, which RouterOS would split into several "+
				"arguments. Write one element for each argument, or use %s", name, name)
		}
	}
	return nil
}

// containerInputs returns the properties that the serializer cannot write: those with two attributes, the maps, and limits.
func containerInputs(d *schema.ResourceData) MikrotikItem {
	item := configuredLimits(d, "memory_max", "swap_max", "shm_size")
	set := func(name string) string { return ListToString(d.Get(name).(*schema.Set).List()) }
	former := func(name, newer string) {
		planned := d.Get(name)
		if text, ok := planned.(string); ok && text != "" {
			item[newer] = text
		} else if names := listNames(planned); len(names) != 0 {
			item[newer] = strings.Join(names, ",")
		} else if configured, _ := configuredLists(d, name); len(configured) == 0 {
			item[newer] = "" // removed, or explicitly empty
		}
		// Otherwise formerName or ignore_changes hides a difference, and the router keeps what it has.
	}

	switch {
	case isConfigured(d, "mountlists"):
		item["mountlists"] = set("mountlists")
	case isConfigured(d, "mounts") || d.HasChange("mounts"):
		former("mounts", "mountlists")
	}
	switch {
	case isConfigured(d, "envlists"):
		item["envlists"] = set("envlists")
	case isConfigured(d, "envlist") || d.HasChange("envlist"):
		former("envlist", "envlists")
	}
	for _, name := range []string{"cmd", "entrypoint"} {
		if isConfigured(d, name+"_args") {
			item[name] = ListToString(d.Get(name + "_args"))
		}
	}
	for _, name := range []string{"env", "hosts", "labels"} {
		if isConfigured(d, name) {
			item[name] = joinPairs(d.Get(name).(map[string]interface{}))
		}
	}
	if !isConfigured(d, "env") && (d.HasChange("env") || d.HasChange("env_wo_version")) {
		item["env"] = ""
		if secret := rawConfigAttr(d.GetRawConfig(), "env_wo"); !secret.IsNull() {
			item["env"] = secret.AsString()
		}
	}

	return item
}

// keepFormerNames saves the former names that formerName has hidden since an import. Without them, their later removal
// would be no change.
func keepFormerNames(d *schema.ResourceData) {
	for name, newer := range map[string]string{"mounts": "mountlists", "envlist": "envlists"} {
		names, known := configuredLists(d, name)
		if !known || len(names) == 0 || len(listNames(d.Get(name))) != 0 || !slices.Equal(names, listNames(d.Get(newer))) {
			continue
		}
		if name == "envlist" {
			_ = d.Set(name, rawConfigAttr(d.GetRawConfig(), name).AsString())
		} else {
			_ = d.Set(name, names)
		}
	}
}

// setContainerInputs is the opposite of containerInputs.
func setContainerInputs(item MikrotikItem, d *schema.ResourceData) {
	split := func(value string) []string {
		if value == "" {
			return nil
		}
		return strings.Split(value, ",")
	}

	_ = d.Set("mountlists", split(item["mountlists"]))
	_ = d.Set("envlists", split(item["envlists"]))
	// These have a value only if the configuration uses them. Otherwise a router with mount lists that Terraform does not
	// manage would show a difference, and a generated configuration would have both cmd and cmd_args.
	if d.Get("mounts").(*schema.Set).Len() != 0 {
		_ = d.Set("mounts", split(item["mountlists"]))
	}
	if d.Get("envlist") != "" {
		_ = d.Set("envlist", item["envlists"])
	}
	for _, name := range []string{"cmd", "entrypoint"} {
		if len(d.Get(name+"_args").([]interface{})) != 0 {
			_ = d.Set(name+"_args", split(item[name]))
		}
	}
	for _, name := range []string{"hosts", "labels"} {
		_ = d.Set(name, splitPairs(item[name]))
	}
	// Variables that Terraform does not manage, or that come from env_wo, can be secrets.
	if len(d.Get("env").(map[string]interface{})) != 0 {
		_ = d.Set("env", splitPairs(item["env"]))
	}
}

func joinPairs(pairs map[string]interface{}) string {
	var parts []string
	for _, key := range slices.Sorted(maps.Keys(pairs)) {
		parts = append(parts, fmt.Sprintf("%s=%v", key, pairs[key]))
	}
	return strings.Join(parts, ",")
}

func splitPairs(text string) map[string]string {
	pairs, last := map[string]string{}, ""
	for _, part := range strings.Split(text, ",") {
		key, value, ok := strings.Cut(part, "=")
		switch {
		case ok:
			pairs[key], last = value, key
		case last != "": // the rest of a value with a comma, which somebody set on the router
			pairs[last] += "," + part
		}
	}
	return pairs
}

// inputsClient adds properties to a create or update.
type inputsClient struct {
	Client
	inputs MikrotikItem
}

func (c inputsClient) SendRequest(method crudMethod, url *URL, item MikrotikItem, result interface{}) error {
	if method == crudCreate || method == crudUpdate || method == crudPost {
		item = maps.Clone(item)
		maps.Copy(item, c.inputs)
	}
	return c.Client.SendRequest(method, url, item, result)
}

// containerClient adds the result of containerInputs, and remembers if the environment variables were sent in an update.
type containerClient struct {
	inputsClient
	envSent bool
}

func newContainerClient(d *schema.ResourceData, m interface{}) *containerClient {
	return &containerClient{inputsClient: inputsClient{m.(Client), containerInputs(d)}}
}

func (c *containerClient) SendRequest(method crudMethod, url *URL, item MikrotikItem, result interface{}) error {
	err := c.inputsClient.SendRequest(method, url, item, result)
	if _, ok := c.inputs["env"]; ok && method == crudUpdate {
		c.envSent = err == nil || commandStateOf(err) != commandNotSent
	}
	if err != nil {
		return err
	}
	if row, ok := result.(*MikrotikItem); ok {
		// REST answers with the whole container, and an empty number is an error for the reader. A full read follows.
		maps.DeleteFunc(*row, func(_, value string) bool { return value == "" })
	}
	return nil
}

// containerRepullGrace is how long the download may take to show up in the flags of the container. Until then they can
// still be those from before the command.
var containerRepullGrace = 10 * time.Second

// containerRepullPoll is the time between two reads. Zero lets it grow from 100 ms to 10 s, tests set a short one.
var containerRepullPoll time.Duration

// containerRepullFailedReads is how many reads in a row may fail during the download.
const containerRepullFailedReads = 5

// repullContainer sends /container/repull once and waits for the download. The container must be stopped. It returns the
// state of the container, and for an error whether it is safe to start the container: the command did not run, or no download showed up in time.
func repullContainer(ctx context.Context, s map[string]*schema.Schema, d *schema.ResourceData, m interface{}) (state string, untouched bool, err error) {
	command := s[MetaResourcePath].Default.(string) + "/repull"
	refresh := containerStateRefresh(s, d, m)

	_, before, err := refresh()
	if err != nil {
		return "", true, fmt.Errorf("%s was not sent: %w", command, err)
	}

	rows := []MikrotikItem{}
	cmdErr := m.(Client).SendRequest(crudExecute, &URL{Path: command}, MikrotikItem{"number": d.Id()}, &rows)
	if cmdErr == nil {
		cmdErr = rowFailure(command, rows)
	}
	if cmdErr != nil {
		switch commandStateOf(cmdErr) {
		case commandNotSent:
			return before, true, fmt.Errorf("%s was not sent, so it did not run: %s", command, commandCause(cmdErr))
		case commandRejected:
			return before, true, fmt.Errorf("RouterOS rejected %s, so it did not run: %s", command, commandCause(cmdErr))
		case commandFailed:
			return "", false, fmt.Errorf("%s ran and failed: %s", command, commandCause(cmdErr))
		}
	}

	downloading := []string{"pulling", "extracting", "downloading/extracting"}
	sent, seen, failedReads := time.Now(), false, 0
	state = before
	wait := &retry.StateChangeConf{
		Pending: append([]string{"requested", "stopping", "starting", "starting-with-healthcheck"}, downloading...),
		Target:  []string{"stopped", "running"},
		Timeout: d.Timeout(schema.TimeoutUpdate), PollInterval: containerRepullPoll,
		Refresh: func() (interface{}, string, error) {
			res, current, err := refresh()
			if err != nil {
				if failedReads++; failedReads > containerRepullFailedReads {
					return nil, "", err
				}
				return state, "requested", nil
			}
			state, failedReads = current, 0
			seen = seen || slices.Contains(downloading, current)
			if !seen && current == before {
				if time.Since(sent) < containerRepullGrace {
					return res, "requested", nil
				}
				if cmdErr != nil {
					untouched = current == "stopped"
					return nil, "", errors.New("the container shows no download")
				}
			}
			return res, current, nil
		},
	}
	if _, err := wait.WaitForStateContext(ctx); err != nil {
		switch {
		case state == "download/extract failed" && (seen || cmdErr == nil):
			return state, false, fmt.Errorf("%s ran, but RouterOS failed to download or extract the image of container %s. "+
				"The container is not started. The log of the router has the reason", command, d.Id())
		case cmdErr != nil:
			return state, untouched, fmt.Errorf("%s was sent and may have run, but its result is not known: %s; %w. The provider "+
				"does not send it again in this apply", command, commandCause(cmdErr), err)
		default:
			return state, false, fmt.Errorf("%s ran, but its end was not seen: %w", command, err)
		}
	}

	return state, false, nil
}
