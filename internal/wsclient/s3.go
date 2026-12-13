package wsclient

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/PjSalty/terraform-provider-truenas/internal/types"
)

// JSON-RPC methods of the S3 service, new in TrueNAS 27.0: s3.{config,update},
// s3.accesskey.{...} and sharing.s3.{...}. An older server answers
// method-not-found to all of them.

// callS3 calls one of these methods and decodes the answer into out, unless
// out is nil. what describes the call for an error message.
func (c *Client) callS3(ctx context.Context, method string, params []interface{}, opts CallOptions, what string, out interface{}) error {
	tflog.Trace(ctx, method+" (ws) start")
	result, err := c.Call(ctx, method, params, opts)
	if err != nil {
		if isMethodUnknown(err) {
			return fmt.Errorf("%s: the S3 service requires TrueNAS 27.0 or newer. "+
				"This server has no %s method (%w)", what, method, err)
		}
		return fmt.Errorf("%s: %w", what, err)
	}
	if out != nil {
		if err := json.Unmarshal(result, out); err != nil {
			return fmt.Errorf("%s: parsing the response: %w", what, err)
		}
	}
	tflog.Trace(ctx, method+" (ws) success")
	return nil
}

var s3Read = CallOptions{Read: true, Idempotent: true}

// GetS3Config retrieves the configuration of the S3 service.
func (c *Client) GetS3Config(ctx context.Context) (*types.S3Config, error) {
	var cfg types.S3Config
	if err := c.callS3(ctx, "s3.config", nil, s3Read, "getting the S3 configuration", &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// UpdateS3Config changes the configuration of the S3 service.
func (c *Client) UpdateS3Config(ctx context.Context, req *types.S3ConfigUpdateRequest) (*types.S3Config, error) {
	var cfg types.S3Config
	if err := c.callS3(ctx, "s3.update", []interface{}{req}, CallOptions{Idempotent: true},
		"updating the S3 configuration", &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// GetS3AccessKey retrieves an S3 access key by ID. The secret is not in it.
func (c *Client) GetS3AccessKey(ctx context.Context, id int) (*types.S3AccessKey, error) {
	var key types.S3AccessKey
	if err := c.callS3(ctx, "s3.accesskey.get_instance", []interface{}{id}, s3Read,
		fmt.Sprintf("getting S3 access key %d", id), &key); err != nil {
		return nil, err
	}
	return &key, nil
}

// ListS3AccessKeys retrieves all S3 access keys, without their secrets.
func (c *Client) ListS3AccessKeys(ctx context.Context) ([]types.S3AccessKey, error) {
	var keys []types.S3AccessKey
	if err := c.callS3(ctx, "s3.accesskey.query", nil, s3Read, "listing S3 access keys", &keys); err != nil {
		return nil, err
	}
	return keys, nil
}

// CreateS3AccessKey creates an S3 access key. Only this answer has the secret.
func (c *Client) CreateS3AccessKey(ctx context.Context, req *types.S3AccessKeyCreateRequest) (*types.S3AccessKey, error) {
	var key types.S3AccessKey
	if err := c.callS3(ctx, "s3.accesskey.create", []interface{}{req}, CallOptions{},
		fmt.Sprintf("creating S3 access key %q", req.Name), &key); err != nil {
		return nil, err
	}
	return &key, nil
}

// UpdateS3AccessKey changes an S3 access key.
func (c *Client) UpdateS3AccessKey(ctx context.Context, id int, req *types.S3AccessKeyUpdateRequest) (*types.S3AccessKey, error) {
	var key types.S3AccessKey
	if err := c.callS3(ctx, "s3.accesskey.update", []interface{}{id, req}, CallOptions{},
		fmt.Sprintf("updating S3 access key %d", id), &key); err != nil {
		return nil, err
	}
	return &key, nil
}

// DeleteS3AccessKey deletes an S3 access key.
func (c *Client) DeleteS3AccessKey(ctx context.Context, id int) error {
	return c.callS3(ctx, "s3.accesskey.delete", []interface{}{id}, CallOptions{},
		fmt.Sprintf("deleting S3 access key %d", id), nil)
}

// GetS3Bucket retrieves an S3 bucket by ID.
func (c *Client) GetS3Bucket(ctx context.Context, id int) (*types.S3Bucket, error) {
	var bucket types.S3Bucket
	if err := c.callS3(ctx, "sharing.s3.get_instance", []interface{}{id}, s3Read,
		fmt.Sprintf("getting S3 bucket %d", id), &bucket); err != nil {
		return nil, err
	}
	return &bucket, nil
}

// ListS3Buckets retrieves all S3 buckets.
func (c *Client) ListS3Buckets(ctx context.Context) ([]types.S3Bucket, error) {
	var buckets []types.S3Bucket
	if err := c.callS3(ctx, "sharing.s3.query", nil, s3Read, "listing S3 buckets", &buckets); err != nil {
		return nil, err
	}
	return buckets, nil
}

// CreateS3Bucket creates an S3 bucket. With the BUCKET layout TrueNAS creates
// its dataset as well.
func (c *Client) CreateS3Bucket(ctx context.Context, req *types.S3BucketCreateRequest) (*types.S3Bucket, error) {
	var bucket types.S3Bucket
	if err := c.callS3(ctx, "sharing.s3.create", []interface{}{req}, CallOptions{},
		fmt.Sprintf("creating S3 bucket %q", req.Name), &bucket); err != nil {
		return nil, err
	}
	return &bucket, nil
}

// UpdateS3Bucket changes an S3 bucket.
func (c *Client) UpdateS3Bucket(ctx context.Context, id int, req *types.S3BucketUpdateRequest) (*types.S3Bucket, error) {
	var bucket types.S3Bucket
	if err := c.callS3(ctx, "sharing.s3.update", []interface{}{id, req}, CallOptions{},
		fmt.Sprintf("updating S3 bucket %d", id), &bucket); err != nil {
		return nil, err
	}
	return &bucket, nil
}

// DeleteS3Bucket takes an S3 bucket out of service. Its dataset and the
// objects in it stay.
func (c *Client) DeleteS3Bucket(ctx context.Context, id int) error {
	return c.callS3(ctx, "sharing.s3.delete", []interface{}{id}, CallOptions{},
		fmt.Sprintf("deleting S3 bucket %d", id), nil)
}
