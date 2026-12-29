package routeros

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/action/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// https://manual.mikrotik.com/docs/7.25/cli-reference/system/reboot/
type systemRebootAction struct{ routerAction }

type systemRebootActionModel struct {
	Wait    types.Bool   `tfsdk:"wait"`
	Timeout types.String `tfsdk:"timeout"`
}

const systemRebootTimeout = "5m"

// Variables for the tests.
var (
	restartPollInterval = 2 * time.Second

	// lookupTimeout limits one attempt to read the result of a command from a router that may not answer.
	lookupTimeout = 10 * time.Second

	// rebootReplyTimeout leaves time to look for the restart if the router goes down without closing the connection.
	rebootReplyTimeout = 30 * time.Second
)

// restart is a restart that an action caused: the uptime before it and the time of the command.
type restart struct {
	before time.Duration
	sent   time.Time
}

// restartQueue lets one action at a time restart the router, because Terraform runs the triggers of independent resources
// in parallel. It is global: Terraform runs a provider process for each provider configuration.
type restartQueue struct {
	slot     chan struct{}
	last     restart
	finished time.Time
}

var restarts = &restartQueue{slot: make(chan struct{}, 1)}

// enter waits for its turn. If another action restarted the router meanwhile, it returns that restart. The caller has to
// call leave, with its own restart if it caused one.
func (q *restartQueue) enter(ctx context.Context) (previous *restart, leave func(*restart), err error) {
	arrived := time.Now()
	select {
	case q.slot <- struct{}{}:
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
	if q.finished.After(arrived) {
		last := q.last
		previous = &last
	}

	return previous, func(own *restart) {
		if own != nil {
			q.last, q.finished = *own, time.Now()
		}
		<-q.slot
	}, nil
}

func newSystemRebootAction() action.Action { return &systemRebootAction{} }

func (*systemRebootAction) Metadata(_ context.Context, req action.MetadataRequest, resp *action.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_system_reboot"
}

func (*systemRebootAction) Schema(_ context.Context, _ action.SchemaRequest, resp *action.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Reboots the router (`/system/reboot`). **This interrupts all traffic through the router** " +
			"until it is up again.",
		Attributes: map[string]schema.Attribute{
			"wait": schema.BoolAttribute{
				Optional: true,
				MarkdownDescription: "Whether to wait until the router has restarted and answers again. The uptime of the router " +
					"proves the restart. With `false`, later operations in the same run can fail while the router is down. " +
					"Defaults to `true`.",
			},
			"timeout": timeoutAttribute(systemRebootTimeout, " This includes the wait."),
		},
	}
}

func (a *systemRebootAction) Invoke(ctx context.Context, req action.InvokeRequest, resp *action.InvokeResponse) {
	var data systemRebootActionModel
	// An action without a config block has a null configuration, which Get rejects.
	if !req.Config.Raw.IsNull() {
		resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel, client := a.start(ctx, data.Timeout, systemRebootTimeout, &resp.Diagnostics)
	if client == nil {
		return
	}
	defer cancel()

	const command = "/system/reboot"
	wait := data.Wait.IsNull() || data.Wait.ValueBool()

	previous, leave, err := restarts.enter(ctx)
	if err != nil {
		resp.Diagnostics.AddError("The command was not sent", fmt.Sprintf("%s did not run: another action was still restarting the router: %s", command, err))
		return
	}
	var own *restart
	defer func() { leave(own) }()

	if previous != nil {
		sendProgress(ctx, resp, "Another action has just restarted the router, so this one does not")
		if wait {
			if _, err := waitForRestart(ctx, client, previous.before, previous.sent, nil); err != nil {
				resp.Diagnostics.AddError("The restart is not confirmed", err.Error())
			}
		}
		return
	}

	before, err := readRouterUptime(ctx, client)
	if err != nil {
		resp.Diagnostics.AddError("The router does not answer", fmt.Sprintf("%s did not run: %s", command, err))
		return
	}

	sendProgress(ctx, resp, "Rebooting the router")
	sent := time.Now()
	replyCtx, cancelReply := context.WithTimeout(ctx, rebootReplyTimeout)
	defer cancelReply()
	_, err = runCommand(replyCtx, client, command, MikrotikItem{})
	if err != nil && commandStateOf(err) != commandUnknown {
		addCommandError(ctx, &resp.Diagnostics, command, err)
		return
	}
	client.dropConnections()

	if !wait {
		var netErr net.Error
		var cmdErr *commandError
		switch {
		case err == nil:
		// An HTTP reply such as "Session closed" can also mean that the command waited behind another request and never ran.
		case ctx.Err() != nil || (errors.As(err, &netErr) && netErr.Timeout()) || (errors.As(err, &cmdErr) && cmdErr.replied):
			addCommandError(ctx, &resp.Diagnostics, command, err)
		default:
			resp.Diagnostics.AddWarning("The reboot is not confirmed", fmt.Sprintf("The router ended the connection without a "+
				"reply to %s, as it does when it goes down: %s. With wait = true, the action makes sure that it restarted.",
				command, commandCause(err)))
		}
		if !resp.Diagnostics.HasError() {
			own = &restart{before, sent}
		}
		return
	}

	cmdErr := err
	uptime, err := waitForRestart(ctx, client, before, sent, nil)
	if err != nil {
		detail := err.Error()
		if cmdErr != nil {
			detail += fmt.Sprintf(". %s ended with: %s.", command, commandCause(cmdErr))
		}
		resp.Diagnostics.AddError("The restart is not confirmed", detail)
		return
	}
	own = &restart{before, sent}
	sendProgress(ctx, resp, "The router restarted and has been up for %s", uptime)
}

func readRouterUptime(ctx context.Context, client contextClient) (time.Duration, error) {
	resources, err := ReadItemsFilteredWithProplist(nil, []string{"uptime"}, "/system/resource", client.withContext(ctx))
	if err != nil {
		return 0, err
	}
	if len(*resources) == 0 {
		return 0, errors.New("the router reports no uptime")
	}
	seconds, err := parseDuration((*resources)[0]["uptime"])
	if err != nil {
		return 0, fmt.Errorf("uptime %q: %w", (*resources)[0]["uptime"], err)
	}
	whole, _ := seconds.Int64()

	return time.Duration(whole) * time.Second, nil
}

// restarted tells a new boot from the old session that still answers. Uptime only grows, so a lower one is a new boot.
// A router that had just started can report a higher one after its next boot. That one is still shorter than the time
// since the command, while the uptime of the old boot is longer.
func restarted(before, after, elapsed time.Duration) bool {
	return after < before || after < elapsed
}

// waitForRestart returns the uptime once the router has started again after the time sent. check, if any, runs whenever
// the old boot still answers and can end the wait with an error.
func waitForRestart(ctx context.Context, client contextClient, before time.Duration, sent time.Time, check func(context.Context) error) (time.Duration, error) {
	var uptime time.Duration
	state := "it did not answer"

	err := waitUntil(ctx, restartPollInterval, func() (bool, error) {
		readCtx, cancel := context.WithTimeout(ctx, lookupTimeout)
		defer cancel()

		elapsed := time.Since(sent)
		after, err := readRouterUptime(readCtx, client)
		if err != nil {
			if ctx.Err() == nil {
				state = "it does not answer: " + err.Error()
			}
			return false, nil
		}
		if restarted(before, after, elapsed) {
			uptime = after
			return true, nil
		}

		state = "it still runs since before the command"
		if check != nil {
			return false, check(readCtx)
		}
		return false, nil
	})
	// Other operations may have connected while the router was going down.
	client.dropConnections()

	switch {
	case errors.Is(err, context.Canceled):
		return 0, errors.New("the action was cancelled while it waited for the router. The command was sent and may have run")
	case errors.Is(err, context.DeadlineExceeded):
		return 0, fmt.Errorf("the router did not restart within the timeout: %s. The command was sent and may have run", state)
	}

	return uptime, err
}
