package routeros

import (
	"slices"
	"testing"
)

// queryClient records the query of every request.
type queryClient struct {
	Client
	transport TransportType
	queries   [][]string
}

func (c *queryClient) GetTransport() TransportType { return c.transport }

func (c *queryClient) SendRequest(_ crudMethod, url *URL, _ MikrotikItem, _ interface{}) error {
	c.queries = append(c.queries, slices.Clone(url.Query))
	return nil
}

func TestReadItemsFilteredKeepsFilter(t *testing.T) {
	for _, tc := range []struct {
		name      string
		transport TransportType
		want      []string
	}{
		{"API", TransportAPI, []string{"?=name=a", "?=disabled=no"}},
		{"REST", TransportREST, []string{"name=a", "disabled=no"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &queryClient{transport: tc.transport}
			filter := []string{"name=a", "disabled=no"}
			for range 2 {
				if _, err := ReadItemsFiltered(filter, "/ip/pool", client); err != nil {
					t.Fatal(err)
				}
			}

			if want := []string{"name=a", "disabled=no"}; !slices.Equal(filter, want) {
				t.Errorf("the filter of the caller is now %q, want %q", filter, want)
			}
			for i, query := range client.queries {
				if !slices.Equal(query, tc.want) {
					t.Errorf("query %d = %q, want %q", i+1, query, tc.want)
				}
			}
		})
	}
}
