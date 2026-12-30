package routeros

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/go-routeros/routeros/v3"
)

type ApiClient struct {
	ctx       context.Context
	HostURL   string
	Username  string
	Password  string
	Version   string
	Build     string
	Transport TransportType
	extra     *ExtraParams
	pool      *apiPool
	// requestCtx limits the requests of a client made by withContext, instead of the timeout of the pool.
	requestCtx context.Context
}

func (c *ApiClient) withContext(ctx context.Context) Client {
	bound := *c
	bound.ctx, bound.requestCtx = ctx, ctx

	return &bound
}

// apiInterrupted tells whether the router ended a command that was already running, which is category 2 of an error reply:
// https://manual.mikrotik.com/docs/developer-guides/api/
func apiInterrupted(err error) bool {
	var deviceErr *routeros.DeviceError
	return errors.As(err, &deviceErr) && deviceErr.Sentence != nil && deviceErr.Sentence.Map["category"] == "2"
}

func (c *ApiClient) dropConnections() { c.pool.expire() }

func (c *ApiClient) GetRouterOSBuild() string {
	return c.Build
}

func (c *ApiClient) GetRouterOSVersion() string {
	return c.Version
}

var (
	apiMethodName = map[crudMethod]string{
		crudCreate:      "/add",
		crudRead:        "/print",
		crudUpdate:      "/set",
		crudDelete:      "/remove",
		crudPost:        "/set",
		crudImport:      "/import",
		crudSign:        "/sign",
		crudSignViaScep: "/add-scep",
		crudRemove:      "/remove",
		crudRevoke:      "/issued-revoke",
		crudMove:        "/move",
		crudStart:       "/start",
		crudStop:        "/stop",
		crudGenerateKey: "/generate-key",
		crudExecute:     "",
	}
)

func (c *ApiClient) GetExtraParams() *ExtraParams {
	return c.extra
}

func (c *ApiClient) GetTransport() TransportType {
	return c.Transport
}

func (c *ApiClient) SendRequest(method crudMethod, url *URL, item MikrotikItem, result interface{}) error {
	privateBody := method == crudExecute || url.Path == "/app" || strings.HasPrefix(url.Path, "/app/")

	// https://help.mikrotik.com/docs/display/ROS/API
	// /interface/vlan/print + '?.id=*39' + '?type=vlan'
	cmd := url.GetApiCmd()
	// The first element is the Path
	cmd[0] += apiMethodName[method]

	// Marshal
	for fieldName, fieldValue := range item {
		cmd = append(cmd, fmt.Sprintf("=%s=%s", fieldName, fieldValue))
	}
	if privateBody {
		ColorizedDebug(c.ctx, "execute command: "+url.Path)
	} else {
		ColorizedDebug(c.ctx, "request body:  "+strings.Join(redactAPIWords(cmd), " "))
	}

	ctx := c.requestCtx
	if ctx == nil {
		ctx = context.Background()
	}

	session, err := c.pool.acquireContext(ctx)
	if err != nil {
		return &commandError{text: err.Error(), state: commandNotSent, cause: err}
	}

	resp, usable, err := session.runContext(ctx, cmd, c.pool.timeout)
	c.pool.release(session, usable)
	if err != nil {
		if privateBody {
			state, interrupted := commandUnknown, apiInterrupted(err)
			if sessionUsable(err) && !interrupted {
				state = commandRejected
			}
			return &commandError{
				text: fmt.Sprintf("RouterOS command %s failed", url.Path), state: state, cause: err, replied: interrupted,
			}
		}
		return redactError(err, item)
	}

	if !privateBody {
		ColorizedDebug(c.ctx, "response body: "+redactReply(resp))
	}

	if result == nil {
		return nil
	}

	// Unmarshal

	switch r := result.(type) {
	case *MikrotikItem:
		// Only ID returned.
		// !done @ [{`ret` `*7F`}]
		if len(resp.Re) == 0 {
			for k, v := range resp.Done.Map {
				(*r)[k] = v
			}
			break
		}

		// Fill in only one item.
		for k, v := range resp.Re[0].Map {
			(*r)[k] = v
		}
	case *[]MikrotikItem:
		// !re
		for _, sentence := range resp.Re {
			m := MikrotikItem{}
			for k, v := range sentence.Map {
				m[k] = v
			}
			*r = append(*r, m)
		}
		// Some operational commands put their only result in !done, not !re.
		if len(resp.Re) == 0 && resp.Done != nil && len(resp.Done.Map) != 0 {
			row := MikrotikItem{}
			for k, v := range resp.Done.Map {
				row[k] = v
			}
			*r = append(*r, row)
		}

		// !done @ [] is empty...
	default:
		panic("[SendRequest] type " + reflect.TypeOf(result).String() + " is not supported for API response unmarshaling.")
	}

	return nil
}
