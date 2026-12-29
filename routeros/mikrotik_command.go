package routeros

import (
	"context"
	"errors"
)

// commandState is what is known about a command that did not succeed. Only a command that is certain not to have run may
// be reported as such: repeating a reboot or an upgrade is not harmless.
type commandState int

const (
	commandUnknown  commandState = iota // it was sent, and the reply did not arrive or did not tell the result
	commandNotSent                      // the router never received it
	commandRejected                     // the router answered with an error
	commandFailed                       // it ran, and the router reported a failure in its reply
)

// commandError keeps the state and the cause of a failed request. Error returns the text without the cause, because the
// router can repeat an argument in its reply.
type commandError struct {
	text  string
	state commandState
	cause error
	// replied is set when the result is unknown although a reply arrived, so the connection did not just end.
	replied bool
}

func (e *commandError) Error() string { return e.text }
func (e *commandError) Unwrap() error { return e.cause }

func commandStateOf(err error) commandState {
	var cmdErr *commandError
	if errors.As(err, &cmdErr) {
		return cmdErr.state
	}

	return commandUnknown
}

// commandCause is the reason the router or the connection gave. It can contain arguments of the command.
func commandCause(err error) string {
	var cmdErr *commandError
	if errors.As(err, &cmdErr) && cmdErr.cause != nil {
		return cmdErr.cause.Error()
	}

	return err.Error()
}

// contextClient is a client whose requests can be limited by a context instead of the provider's rest_timeout.
type contextClient interface {
	Client
	withContext(ctx context.Context) Client
	// dropConnections makes later requests connect again, because the router ended its sessions.
	dropConnections()
}
