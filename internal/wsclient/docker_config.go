package wsclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/PjSalty/terraform-provider-truenas/internal/types"
)

// decodeDockerConfig reads a docker configuration and gives it the form of
// TrueNAS 27.0, whichever version it came from.
func decodeDockerConfig(data json.RawMessage, v ServerVersion) (*types.DockerConfig, error) {
	var config types.DockerConfig
	if err := json.Unmarshal(data, &config); err != nil {
		return nil, err
	}
	if v.AtLeast(27, 0) {
		config.NVIDIA = nil
		return &config, nil
	}
	config.SplitMirrors = true
	for _, url := range config.InsecureRegistryMirrors {
		config.RegistryMirrors = append(config.RegistryMirrors, types.DockerRegistryMirror{URL: url, Insecure: true})
	}
	for _, url := range config.SecureRegistryMirrors {
		config.RegistryMirrors = append(config.RegistryMirrors, types.DockerRegistryMirror{URL: url})
	}
	return &config, nil
}

// GetDockerConfig retrieves the configuration of the apps service.
func (c *Client) GetDockerConfig(ctx context.Context) (*types.DockerConfig, error) {
	tflog.Trace(ctx, "GetDockerConfig (ws) start")

	v, err := c.ServerVersion(ctx)
	if err != nil {
		return nil, err
	}
	result, err := c.Call(ctx, "docker.config", nil, CallOptions{Read: true, Idempotent: true})
	if err != nil {
		return nil, fmt.Errorf("getting docker config: %w", err)
	}
	config, err := decodeDockerConfig(result, v)
	if err != nil {
		return nil, fmt.Errorf("parsing docker config response: %w", err)
	}

	tflog.Trace(ctx, "GetDockerConfig (ws) success")
	return config, nil
}

// UpdateDockerConfig changes the configuration of the apps service.
//
// docker.update is a job: it can stop every app, restart docker and copy the
// apps to another pool.
func (c *Client) UpdateDockerConfig(ctx context.Context, req *types.DockerConfigUpdateRequest) (*types.DockerConfig, error) {
	tflog.Trace(ctx, "UpdateDockerConfig (ws) start")

	v, err := c.ServerVersion(ctx)
	if err != nil {
		return nil, err
	}
	body := *req
	switch {
	case v.AtLeast(27, 0):
		if req.NVIDIA != nil {
			return nil, errors.New("nvidia is not a docker setting on TrueNAS 27.0 and newer; " +
				"use the nvidia argument of truenas_system_advanced")
		}
	case req.RegistryMirrors != nil:
		body.RegistryMirrors = nil
		body.SecureRegistryMirrors, body.InsecureRegistryMirrors = []string{}, []string{}
		for _, m := range req.RegistryMirrors {
			if m.Insecure {
				body.InsecureRegistryMirrors = append(body.InsecureRegistryMirrors, m.URL)
			} else {
				body.SecureRegistryMirrors = append(body.SecureRegistryMirrors, m.URL)
			}
		}
	}

	result, err := c.CallJob(ctx, "docker.update", []interface{}{&body}, CallOptions{}, 0)
	if err != nil {
		return nil, fmt.Errorf("updating docker config: %w", err)
	}
	config, err := decodeDockerConfig(result, v)
	if err != nil {
		return nil, fmt.Errorf("parsing docker config update response: %w", err)
	}

	tflog.Trace(ctx, "UpdateDockerConfig (ws) success")
	return config, nil
}
