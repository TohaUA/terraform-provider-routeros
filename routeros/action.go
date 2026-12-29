package routeros

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/action/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// routerAction is the part the actions share: the client, looked up when the action runs, and its time limit.
type routerAction struct {
	getClient frameworkClientFunc
}

func (a *routerAction) Configure(_ context.Context, req action.ConfigureRequest, resp *action.ConfigureResponse) {
	// Terraform validates a configuration before it configures the provider.
	if req.ProviderData == nil {
		return
	}

	getClient, ok := req.ProviderData.(frameworkClientFunc)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data", fmt.Sprintf("Got %T.", req.ProviderData))
		return
	}
	a.getClient = getClient
}

func timeoutAttribute(defaultValue, note string) schema.StringAttribute {
	return schema.StringAttribute{
		Optional: true,
		MarkdownDescription: "How long the whole action may take, for example `90s` or `10m`. It applies instead of the " +
			"provider's `rest_timeout`. Defaults to `" + defaultValue + "`." + note,
		Validators: []validator.String{timeoutValidator{}},
	}
}

// restLimitNote is about the limit in https://manual.mikrotik.com/docs/developer-guides/rest-api/
const restLimitNote = " With REST, the router ends every command after 60 seconds, so a longer one needs the native API."

// start returns the client and a context that ends with the timeout.
func (a *routerAction) start(ctx context.Context, timeout types.String, defaultValue string, diags *diag.Diagnostics) (context.Context, context.CancelFunc, contextClient) {
	if a.getClient == nil {
		diags.AddError("Provider not configured", "The action needs a configured provider.")
		return nil, nil, nil
	}
	client, err := a.getClient()
	if err != nil {
		diags.AddError("Provider not configured", err.Error())
		return nil, nil, nil
	}
	bound, ok := client.(contextClient)
	if !ok {
		diags.AddError("Unexpected client", fmt.Sprintf("Got %T.", client))
		return nil, nil, nil
	}

	value := defaultValue
	if !timeout.IsNull() {
		value = timeout.ValueString()
	}
	limit, err := time.ParseDuration(value)
	if err != nil {
		diags.AddError("Invalid timeout", err.Error())
		return nil, nil, nil
	}

	ctx, cancel := context.WithTimeout(ctx, limit)
	return ctx, cancel, bound
}

// sendProgress keeps quiet once ctx is done: nobody receives the message then, and sending it would block for ever.
func sendProgress(ctx context.Context, resp *action.InvokeResponse, format string, args ...any) {
	if ctx.Err() == nil {
		resp.SendProgress(action.InvokeProgressEvent{Message: fmt.Sprintf(format, args...)})
	}
}

// runCommand sends a command once. A reply that ends with a failure in its rows is an error too.
func runCommand(ctx context.Context, client contextClient, path string, args MikrotikItem) ([]MikrotikItem, error) {
	rows := []MikrotikItem{}
	if err := client.withContext(ctx).SendRequest(crudExecute, &URL{Path: path}, args, &rows); err != nil {
		return nil, err
	}

	return rows, rowFailure(path, rows)
}

// rowFailure finds the failure RouterOS reports as progress instead of an error, as in
// "status: ERROR: IPv4: server is not responding". Only the last value counts: a command can go on after an error.
func rowFailure(path string, rows []MikrotikItem) error {
	for _, name := range []string{"status", "progress"} {
		value := lastValue(rows, name)
		if text := strings.ToLower(value); strings.HasPrefix(text, "error") || strings.HasPrefix(text, "fail") {
			return &commandError{text: "RouterOS command " + path + " failed", state: commandFailed, cause: errors.New(value)}
		}
	}

	return nil
}

// lastValue returns the value a command reported last. Progress arrives as one row after another.
func lastValue(rows []MikrotikItem, name string) string {
	for _, row := range slices.Backward(rows) {
		if row[name] != "" {
			return row[name]
		}
	}

	return ""
}

// addCommandError tells whether the command ran. Terraform prints the text, so the caller names the secret arguments.
func addCommandError(ctx context.Context, diags *diag.Diagnostics, path string, err error, secrets ...string) {
	cause := commandCause(err)
	for _, secret := range secrets {
		if secret != "" {
			cause = strings.ReplaceAll(cause, secret, "(sensitive value)")
		}
	}

	state := commandStateOf(err)
	switch {
	case state == commandRejected:
		diags.AddError("RouterOS answered with an error", fmt.Sprintf("%s failed: %s", path, cause))
	case state == commandNotSent:
		diags.AddError("The command was not sent", fmt.Sprintf("%s did not run: %s", path, cause))
	case state == commandFailed:
		diags.AddError("RouterOS reported a failure", fmt.Sprintf("%s: %s", path, cause))
	case errors.Is(ctx.Err(), context.Canceled):
		diags.AddError("The action was cancelled", path+" was sent and may have run. Check the router before you run it again.")
	default:
		diags.AddError("The result of the command is not known", fmt.Sprintf("%s was sent and may have run, but the router "+
			"did not report the result: %s. The provider does not send it again. Check the router before you do.", path, cause))
	}
}

// waitUntil calls check until it reports that it is done or fails, or until ctx ends.
func waitUntil(ctx context.Context, interval time.Duration, check func() (done bool, err error)) error {
	for {
		if done, err := check(); done || err != nil {
			return err
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
	}
}

// resultGracePeriod is how long the result of a command that reported success may take to show up in the menus.
const resultGracePeriod = 10 * time.Second

// flashNote is about https://manual.mikrotik.com/docs/system-information-and-utilities/files/ (Storage details).
const flashNote = " If the router has a `flash` directory, start the name with `flash/`, or the file is lost at the next reboot."

// writeFile runs a command that writes a file on the router and checks that the file is there and is a new one.
func (a *routerAction) writeFile(ctx context.Context, client contextClient, path string, args MikrotikItem, name, extension string, resp *action.InvokeResponse, secrets ...string) {
	file := name + extension
	before, err := findFile(ctx, client, file)
	if err != nil {
		resp.Diagnostics.AddError("The router does not answer", fmt.Sprintf("%s did not run: %s", path, err))
		return
	}
	flash, err := findFile(ctx, client, "flash")
	if err != nil {
		resp.Diagnostics.AddError("The router does not answer", fmt.Sprintf("%s did not run: %s", path, err))
		return
	}
	if before != nil {
		// RouterOS shows the time of a file in whole seconds. After one second, a new file cannot have the time of the old.
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}

	sendProgress(ctx, resp, "Writing %s", file)

	if _, err := runCommand(ctx, client, path, args); err != nil {
		addCommandError(ctx, &resp.Diagnostics, path, err, secrets...)
		return
	}

	ctx, cancel := context.WithTimeout(ctx, resultGracePeriod)
	defer cancel()

	var written MikrotikItem
	var lastErr error
	answered := false
	deadline, _ := ctx.Deadline()
	err = waitUntil(ctx, time.Second, func() (bool, error) {
		found, err := findFile(ctx, client, file)
		if err != nil && answered && (ctx.Err() != nil || !time.Now().Before(deadline)) {
			return false, nil // cut off by the end of the time, so the answer before it tells more
		}
		written, lastErr = found, err
		answered = answered || err == nil
		isNew := lastErr == nil && written != nil && (before == nil || written["last-modified"] != before["last-modified"])
		return isNew && written["size"] != "0", nil
	})
	switch {
	case err == nil:
		sendProgress(ctx, resp, "Wrote %s (size %s)", file, written["size"])
		// MikroTik shows it as a directory or as a disk.
		if flash != nil && !strings.HasPrefix(file, "flash/") {
			resp.Diagnostics.AddWarning("The file may not survive a reboot", fmt.Sprintf("The router has a flash storage. "+
				"RouterOS keeps files outside it in memory and loses them at a reboot, unless they are on another disk. "+
				"Use the name \"flash/%s\" to keep the file, or copy it away first.", name))
		}
	case lastErr != nil:
		resp.Diagnostics.AddError("The file was not found",
			fmt.Sprintf("%s reported no error, but the file %q could not be looked up: %s", path, file, lastErr))
	case written != nil && written["size"] == "0":
		resp.Diagnostics.AddError("The file is empty", fmt.Sprintf(
			"%s reported no error, but the file %q is empty. The router may have no space left.", path, file))
	case written != nil:
		resp.Diagnostics.AddError("The file was not written", fmt.Sprintf(
			"%s reported no error, but the file %q is still the one from before the command, last modified %q.",
			path, file, written["last-modified"]))
	default:
		resp.Diagnostics.AddError("The file was not found",
			fmt.Sprintf("%s reported no error, but the file %q is not on the router.", path, file))
	}
}

// findFile returns nil if there is no such file. Without the property list, RouterOS sends the contents of a small file
// along.
func findFile(ctx context.Context, client contextClient, name string) (MikrotikItem, error) {
	files, err := ReadItemsFilteredWithProplist([]string{"name=" + name}, []string{"name", "type", "size", "last-modified"}, "/file", client.withContext(ctx))
	if err != nil || len(*files) == 0 {
		return nil, err
	}

	return (*files)[0], nil
}

type timeoutValidator struct{}

func (timeoutValidator) Description(context.Context) string {
	return "timeout must be a positive duration with units, such as 90s or 10m"
}

func (v timeoutValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v timeoutValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if value, err := time.ParseDuration(req.ConfigValue.ValueString()); err != nil || value <= 0 {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid Attribute Value",
			"The "+v.Description(ctx)+", got: "+req.ConfigValue.String())
	}
}

// notEmptyValidator rejects an empty value. For the name of a file, it also rejects the extension RouterOS adds to it and
// a leading slash, which the names in /file do not have: the action would not find the file.
type notEmptyValidator struct{ extension string }

func (v notEmptyValidator) Description(context.Context) string {
	if v.extension != "" {
		return "value must not be empty, start with / or end with " + v.extension + ", which RouterOS adds itself"
	}

	return "value must not be empty"
}

func (v notEmptyValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v notEmptyValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	value := req.ConfigValue.ValueString()
	if value == "" || (v.extension != "" && (strings.HasPrefix(value, "/") || strings.HasSuffix(value, v.extension))) {
		// The value can be a password.
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid Attribute Value", "The "+v.Description(ctx)+".")
	}
}
