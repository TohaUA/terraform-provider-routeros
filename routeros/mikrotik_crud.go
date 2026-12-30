package routeros

import (
	"context"
	"fmt"
	"strings"
)

// resource path is '/interface/vlan' etc.
// resource query is '/id' or '?.id=*39'.
var (
	errEmptyId   = fmt.Errorf("the resource id not defined")
	errEmptyItem = fmt.Errorf("the item is null")
	errEmptyPath = fmt.Errorf("the resource path not defined")
)

// https://help.mikrotik.com/docs/display/ROS/REST+API

func CreateItem(ctx context.Context, item MikrotikItem, resourcePath string, c Client) (MikrotikItem, error) {
	if item == nil {
		return nil, errEmptyItem
	}
	if resourcePath == "" {
		return nil, errEmptyPath
	}

	var crud = crudCreate

	if cm := ctxGetCrudMethod(ctx); cm != crudUnknown {
		crud = cm
		if c.GetTransport() == TransportREST {
			// apiMethodName[crud] is CLI path
			resourcePath += apiMethodName[crud]
		}
	}

	res := MikrotikItem{}
	err := c.SendRequest(crud, &URL{Path: resourcePath}, item, &res)

	return res, err
}

func ReadItems(id *ItemId, resourcePath string, c Client) (*[]MikrotikItem, error) {
	// id can be empty.

	if resourcePath == "" {
		return nil, errEmptyPath
	}

	url := &URL{Path: resourcePath}

	// If the 'id' is nil, then this is a Datasource reading (resource Path only).
	if id != nil {
		// REST: prevent 404 'Not Found' error by direct resource request (/interface/vlan/*39).
		// Error occurs when a resource has been deleted outside terraform control.
		// But in the case below we have an empty [] or non-empty array [{...}].

		// /interface/vlan?.id=*39
		url.Query = []string{"?" + id.Type.String() + "=" + id.Value}
	}

	var res []MikrotikItem
	err := c.SendRequest(crudRead, url, nil, &res)

	return &res, err
}

func ReadItemsFiltered(filter []string, resourcePath string, c Client) (*[]MikrotikItem, error) {
	if resourcePath == "" {
		return nil, errEmptyPath
	}

	// Filter format: name=value
	// REST query: name=value; name=value
	// API  query: ?=name=value; ?=name=value
	query := filter
	if c.GetTransport() == TransportAPI {
		query = make([]string, 0, len(filter))
		for _, s := range filter {
			query = append(query, "?="+s)
		}
	}
	url := &URL{Path: resourcePath, Query: query}

	var res []MikrotikItem
	err := c.SendRequest(crudRead, url, nil, &res)

	return &res, err
}

// ReadItemsFilteredWithProplist queries resourcePath with the given filters and requests only
// the named RouterOS properties via `.proplist`.
func ReadItemsFilteredWithProplist(filter []string, proplist []string, resourcePath string, c Client) (*[]MikrotikItem, error) {
	if resourcePath == "" {
		return nil, errEmptyPath
	}

	query := make([]string, 0, len(filter)+1)
	if c.GetTransport() == TransportAPI {
		for _, s := range filter {
			query = append(query, "?="+s)
		}
		if len(proplist) > 0 {
			query = append(query, "=.proplist="+strings.Join(proplist, ","))
		}
	} else {
		query = append(query, filter...)
		if len(proplist) > 0 {
			query = append(query, ".proplist="+strings.Join(proplist, ","))
		}
	}

	var res []MikrotikItem
	err := c.SendRequest(crudRead, &URL{Path: resourcePath, Query: query}, nil, &res)

	return &res, err
}

func UpdateItem(id *ItemId, resourcePath string, item MikrotikItem, c Client) (MikrotikItem, error) {
	if id.Value == "" {
		return nil, errEmptyId
	}
	if resourcePath == "" {
		return nil, errEmptyPath
	}

	if c.GetTransport() == TransportREST {
		// /interface/vlan/*39 (keeping literal '*' while escaping metacharacters)
		resourcePath += "/" + escapeRestPathSegment(id.Value)
	} else {
		item[".id"] = id.Value
	}

	res := MikrotikItem{}
	err := c.SendRequest(crudUpdate, &URL{Path: resourcePath}, item, &res)

	return res, err
}

func DeleteItem(id *ItemId, resourcePath string, c Client) error {
	if id.Value == "" {
		return errEmptyId
	}
	if resourcePath == "" {
		return errEmptyPath
	}

	url := &URL{Path: resourcePath}

	if c.GetTransport() == TransportREST {
		// This method is used to delete the record with a specified ID from the menu encoded in the URL.
		// If the deletion has been succeeded, the server responds with an empty response.
		// For example, call to delete the record twice, on second call router will return 404 error.

		// /interface/vlan/*39 (keeping literal '*' while escaping metacharacters)
		url.Path += "/" + escapeRestPathSegment(id.Value)
	} else {
		url.Query = []string{"=.id=" + id.Value}
	}

	return c.SendRequest(crudDelete, url, nil, &MikrotikItem{})
}
