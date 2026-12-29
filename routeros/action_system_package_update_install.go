package routeros

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/action/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// https://manual.mikrotik.com/docs/7.25/cli-reference/system/package/update/install/
type systemPackageUpdateInstallAction struct{ routerAction }

type systemPackageUpdateInstallActionModel struct {
	Timeout types.String `tfsdk:"timeout"`
}

const systemPackageUpdateInstallTimeout = "15m"

// The results of a check, from https://manual.mikrotik.com/docs/getting-started/installation-and-upgrade/upgrade/
const (
	packageUpdateAvailable = "New version is available"
	packageUpdateNone      = "System is already up to date"
)

func newSystemPackageUpdateInstallAction() action.Action { return &systemPackageUpdateInstallAction{} }

func (*systemPackageUpdateInstallAction) Metadata(_ context.Context, req action.MetadataRequest, resp *action.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_system_package_update_install"
}

func (*systemPackageUpdateInstallAction) Schema(_ context.Context, _ action.SchemaRequest, resp *action.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Checks the release channel of the router for another RouterOS version and installs it " +
			"(`/system/package/update`). **Installing reboots the router and interrupts all traffic through it.** If the " +
			"router is up to date, nothing happens.",
		Attributes: map[string]schema.Attribute{
			"timeout": timeoutAttribute(systemPackageUpdateInstallTimeout, " This includes the download and the restart."+restLimitNote),
		},
	}
}

func (a *systemPackageUpdateInstallAction) Invoke(ctx context.Context, req action.InvokeRequest, resp *action.InvokeResponse) {
	var data systemPackageUpdateInstallActionModel
	// An action without a config block has a null configuration, which Get rejects.
	if !req.Config.Raw.IsNull() {
		resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel, client := a.start(ctx, data.Timeout, systemPackageUpdateInstallTimeout, &resp.Diagnostics)
	if client == nil {
		return
	}
	defer cancel()

	const menu = "/system/package/update"
	const check, install = menu + "/check-for-updates", menu + "/install"

	previous, leave, err := restarts.enter(ctx)
	if err != nil {
		resp.Diagnostics.AddError("The command was not sent", fmt.Sprintf("%s did not run: another action was still restarting the router: %s", install, err))
		return
	}
	var own *restart
	defer func() { leave(own) }()
	if previous != nil {
		if _, err := waitForRestart(ctx, client, previous.before, previous.sent, nil); err != nil {
			resp.Diagnostics.AddError("The router does not answer", fmt.Sprintf("%s did not run: %s", install, err))
			return
		}
	}

	sendProgress(ctx, resp, "Checking for updates")
	rows, err := runCommand(ctx, client, check, MikrotikItem{})
	if err != nil {
		addCommandError(ctx, &resp.Diagnostics, check, err)
		return
	}
	status, latest := lastValue(rows, "status"), lastValue(rows, "latest-version")
	if status == packageUpdateNone {
		sendProgress(ctx, resp, "%s", status)
		return
	}
	if status != packageUpdateAvailable || latest == "" {
		resp.Diagnostics.AddError("The check for updates has no clear result", fmt.Sprintf(
			"%s ended with status %q and latest version %q. Nothing was installed.", check, status, latest))
		return
	}

	before, err := readRouterUptime(ctx, client)
	if err != nil {
		resp.Diagnostics.AddError("The router does not answer", fmt.Sprintf("%s did not run: %s", install, err))
		return
	}

	sendProgress(ctx, resp, "Installing RouterOS %s over %s, the router will reboot", latest, lastValue(rows, "installed-version"))
	sent := time.Now()
	// Over REST the router ends the request after 60 seconds, and any reply can be lost in the reboot. Whether the update
	// was installed is only certain after the restart.
	_, installErr := runCommand(ctx, client, install, MikrotikItem{})
	if installErr != nil && (commandStateOf(installErr) != commandUnknown || ctx.Err() != nil) {
		addCommandError(ctx, &resp.Diagnostics, install, installErr)
		return
	}
	client.dropConnections()

	sendProgress(ctx, resp, "Waiting for the router to restart")
	_, err = waitForRestart(ctx, client, before, sent, func(ctx context.Context) error {
		update, err := ReadItemsFilteredWithProplist(nil, []string{"status"}, menu, client.withContext(ctx))
		if err != nil {
			return nil // it may be going down
		}
		if err := rowFailure(install, *update); err != nil {
			return fmt.Errorf("%s: %s", install, commandCause(err))
		}
		return nil
	})
	if err != nil {
		detail := err.Error()
		if installErr != nil {
			detail += fmt.Sprintf(". %s ended with: %s.", install, commandCause(installErr))
			if client.GetTransport() == TransportREST {
				detail += restLimitNote
			}
		}
		resp.Diagnostics.AddError("The update is not confirmed", detail)
		return
	}

	own = &restart{before, sent}

	// The router has just started, so a request can still get lost.
	var version string
	var readErr error
	if err := waitUntil(ctx, restartPollInterval, func() (bool, error) {
		readCtx, cancelRead := context.WithTimeout(ctx, lookupTimeout)
		defer cancelRead()
		var resources *[]MikrotikItem
		resources, readErr = ReadItemsFilteredWithProplist(nil, []string{"version"}, "/system/resource", client.withContext(readCtx))
		if readErr != nil || len(*resources) == 0 {
			return false, nil
		}
		version, _, _ = strings.Cut((*resources)[0]["version"], " ") // "7.25.3 (stable)"
		return version != "", nil
	}); err != nil {
		resp.Diagnostics.AddError("The update is not confirmed", fmt.Sprintf("The router restarted, but its version could not be read: %v", cmp.Or(readErr, err)))
		return
	}
	if version != latest {
		resp.Diagnostics.AddError("The update was not installed", fmt.Sprintf(
			"The router restarted with RouterOS %s instead of %s. Its log tells why.", version, latest))
		return
	}
	sendProgress(ctx, resp, "The router runs RouterOS %s", latest)
}
