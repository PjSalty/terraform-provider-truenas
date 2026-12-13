package wsclient

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/PjSalty/terraform-provider-truenas/internal/types"
)

// callNTPServer runs one system.ntpserver method. action says what is being
// done, for the error message, and out receives the answer.
func (c *Client) callNTPServer(ctx context.Context, method string, params []interface{}, opts CallOptions, action string, out interface{}) error {
	tflog.Trace(ctx, method+" (ws) start")

	result, err := c.Call(ctx, method, params, opts)
	if err != nil {
		return fmt.Errorf("%s: %w", action, err)
	}
	if out != nil {
		if err := json.Unmarshal(result, out); err != nil {
			return fmt.Errorf("%s: parsing the response: %w", action, err)
		}
	}

	tflog.Trace(ctx, method+" (ws) success")
	return nil
}

// GetNTPServer retrieves a time server by ID.
func (c *Client) GetNTPServer(ctx context.Context, id int) (*types.NTPServer, error) {
	var server types.NTPServer
	if err := c.callNTPServer(ctx, "system.ntpserver.get_instance", []interface{}{id},
		CallOptions{Read: true, Idempotent: true}, fmt.Sprintf("getting NTP server %d", id), &server); err != nil {
		return nil, err
	}
	return &server, nil
}

// ListNTPServers retrieves all time servers.
func (c *Client) ListNTPServers(ctx context.Context) ([]types.NTPServer, error) {
	var servers []types.NTPServer
	if err := c.callNTPServer(ctx, "system.ntpserver.query", nil,
		CallOptions{Read: true, Idempotent: true}, "listing NTP servers", &servers); err != nil {
		return nil, err
	}
	return servers, nil
}

// CreateNTPServer adds a time server.
func (c *Client) CreateNTPServer(ctx context.Context, req *types.NTPServerRequest) (*types.NTPServer, error) {
	if req.NTS != nil {
		if err := c.require27(ctx, "nts"); err != nil {
			return nil, err
		}
	}
	var server types.NTPServer
	if err := c.callNTPServer(ctx, "system.ntpserver.create", []interface{}{req}, CallOptions{},
		fmt.Sprintf("creating NTP server %q", req.Address), &server); err != nil {
		return nil, err
	}
	return &server, nil
}

// UpdateNTPServer changes a time server.
func (c *Client) UpdateNTPServer(ctx context.Context, id int, req *types.NTPServerRequest) (*types.NTPServer, error) {
	if req.NTS != nil {
		if err := c.require27(ctx, "nts"); err != nil {
			return nil, err
		}
	}
	var server types.NTPServer
	if err := c.callNTPServer(ctx, "system.ntpserver.update", []interface{}{id, req}, CallOptions{},
		fmt.Sprintf("updating NTP server %d", id), &server); err != nil {
		return nil, err
	}
	return &server, nil
}

// DeleteNTPServer removes a time server.
func (c *Client) DeleteNTPServer(ctx context.Context, id int) error {
	return c.callNTPServer(ctx, "system.ntpserver.delete", []interface{}{id}, CallOptions{},
		fmt.Sprintf("deleting NTP server %d", id), nil)
}
