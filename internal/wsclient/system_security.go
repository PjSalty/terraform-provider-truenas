package wsclient

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/PjSalty/terraform-provider-truenas/internal/types"
)

// GetSystemSecurity retrieves the system security configuration.
func (c *Client) GetSystemSecurity(ctx context.Context) (*types.SystemSecurity, error) {
	tflog.Trace(ctx, "GetSystemSecurity (ws) start")

	result, err := c.Call(ctx, "system.security.config", nil, CallOptions{Read: true, Idempotent: true})
	if err != nil {
		return nil, fmt.Errorf("getting system security config: %w", err)
	}

	var config types.SystemSecurity
	if err := json.Unmarshal(result, &config); err != nil {
		return nil, fmt.Errorf("parsing system security config response: %w", err)
	}

	tflog.Trace(ctx, "GetSystemSecurity (ws) success")
	return &config, nil
}

// UpdateSystemSecurity changes the system security configuration.
//
// system.security.update is a job: it can restart the time service, rewrite
// the password file and, with high availability, restart the other controller.
func (c *Client) UpdateSystemSecurity(ctx context.Context, req *types.SystemSecurityUpdateRequest) (*types.SystemSecurity, error) {
	tflog.Trace(ctx, "UpdateSystemSecurity (ws) start")

	if req.RequireNTS != nil {
		if err := c.require27(ctx, "require_nts"); err != nil {
			return nil, err
		}
	}

	result, err := c.CallJob(ctx, "system.security.update", []interface{}{req}, CallOptions{}, 0)
	if err != nil {
		return nil, fmt.Errorf("updating system security config: %w", err)
	}

	var config types.SystemSecurity
	if err := json.Unmarshal(result, &config); err != nil {
		return nil, fmt.Errorf("parsing system security config update response: %w", err)
	}

	tflog.Trace(ctx, "UpdateSystemSecurity (ws) success")
	return &config, nil
}
