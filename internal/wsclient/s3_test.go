package wsclient

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/PjSalty/terraform-provider-truenas/internal/types"
)

// s3Call is one client method, the JSON-RPC method it has to use, and the
// answer TrueNAS gives.
type s3Call struct {
	method string
	params string
	result interface{}
	call   func(context.Context, *Client) (interface{}, error)
	want   string
}

func s3Calls() map[string]s3Call {
	config := map[string]interface{}{"region": "home", "servers": 1, "default_audit": "ALL"}
	key := map[string]interface{}{"id": 4, "name": "backup", "expires_at": map[string]interface{}{"$date": 1896069600000}}
	bucket := map[string]interface{}{"id": 7, "name": "photos", "audit": nil}
	region := "home"
	return map[string]s3Call{
		"GetS3Config": {"s3.config", `[]`, config,
			func(ctx context.Context, c *Client) (interface{}, error) { return c.GetS3Config(ctx) }, `"default_audit":"ALL"`},
		"UpdateS3Config": {"s3.update", `[{"region":"home","global_grants":[]}]`, config,
			func(ctx context.Context, c *Client) (interface{}, error) {
				return c.UpdateS3Config(ctx, &types.S3ConfigUpdateRequest{Region: &region, GlobalGrants: []types.S3Grant{}})
			}, `"region":"home"`},
		"GetS3AccessKey": {"s3.accesskey.get_instance", `[4]`, key,
			func(ctx context.Context, c *Client) (interface{}, error) { return c.GetS3AccessKey(ctx, 4) }, `"expires_at":{"$date":1896069600000}`},
		"ListS3AccessKeys": {"s3.accesskey.query", `[]`, []interface{}{key},
			func(ctx context.Context, c *Client) (interface{}, error) { return c.ListS3AccessKeys(ctx) }, `"name":"backup"`},
		"CreateS3AccessKey": {"s3.accesskey.create", `[{"name":"backup","username":"svc","enabled":true,"expires_at":null,"manage_buckets":false}]`, key,
			func(ctx context.Context, c *Client) (interface{}, error) {
				return c.CreateS3AccessKey(ctx, &types.S3AccessKeyCreateRequest{Name: "backup", Username: "svc", Enabled: true})
			}, `"id":4`},
		"UpdateS3AccessKey": {"s3.accesskey.update", `[4,{"name":"backup","enabled":false,"expires_at":null,"manage_buckets":true}]`, key,
			func(ctx context.Context, c *Client) (interface{}, error) {
				return c.UpdateS3AccessKey(ctx, 4, &types.S3AccessKeyUpdateRequest{Name: "backup", ManageBuckets: true})
			}, `"id":4`},
		"DeleteS3AccessKey": {"s3.accesskey.delete", `[4]`, true,
			func(ctx context.Context, c *Client) (interface{}, error) { return nil, c.DeleteS3AccessKey(ctx, 4) }, `null`},
		"GetS3Bucket": {"sharing.s3.get_instance", `[7]`, bucket,
			func(ctx context.Context, c *Client) (interface{}, error) { return c.GetS3Bucket(ctx, 7) }, `"name":"photos"`},
		"ListS3Buckets": {"sharing.s3.query", `[]`, []interface{}{bucket},
			func(ctx context.Context, c *Client) (interface{}, error) { return c.ListS3Buckets(ctx) }, `"name":"photos"`},
		"CreateS3Bucket": {"sharing.s3.create", `[{"name":"photos","enabled":true,"owner":"svc",` +
			`"object_lock_default_mode":null,"object_lock_default_days":null,"audit":null,"audit_overflow":null}]`, bucket,
			func(ctx context.Context, c *Client) (interface{}, error) {
				return c.CreateS3Bucket(ctx, &types.S3BucketCreateRequest{
					S3BucketOptions: types.S3BucketOptions{Name: "photos", Owner: "svc", Enabled: true},
				})
			}, `"id":7`},
		"UpdateS3Bucket": {"sharing.s3.update", `[7,{"name":"photos","enabled":false,"owner":"svc","grants":[{"principal_type":"EVERYONE","xid":null,"access":"READONLY"}],` +
			`"object_lock_default_mode":null,"object_lock_default_days":null,"audit":[],"audit_overflow":null}]`, bucket,
			func(ctx context.Context, c *Client) (interface{}, error) {
				return c.UpdateS3Bucket(ctx, 7, &types.S3BucketUpdateRequest{S3BucketOptions: types.S3BucketOptions{
					Name: "photos", Owner: "svc", Audit: &types.S3AuditMask{},
					Grants: []types.S3Grant{{PrincipalType: "EVERYONE", Access: "READONLY"}},
				}})
			}, `"id":7`},
		"DeleteS3Bucket": {"sharing.s3.delete", `[7]`, true,
			func(ctx context.Context, c *Client) (interface{}, error) { return nil, c.DeleteS3Bucket(ctx, 7) }, `null`},
	}
}

func canonicalJSON(t *testing.T, v interface{}) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestS3_calls(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	for name, tc := range s3Calls() {
		t.Run(name, func(t *testing.T) {
			var gotMethod string
			var gotParams []interface{}
			c, _ := NewTestServer(t, func(_ context.Context, m string, params []interface{}) (interface{}, *RPCError) {
				gotMethod, gotParams = m, params
				return tc.result, nil
			}).NewClient(ctx)

			got, err := tc.call(ctx, c)
			if err != nil {
				t.Fatal(err)
			}
			if gotMethod != tc.method {
				t.Errorf("called %s, want %s", gotMethod, tc.method)
			}
			var want []interface{}
			if err := json.Unmarshal([]byte(tc.params), &want); err != nil {
				t.Fatal(err)
			}
			if len(gotParams)+len(want) > 0 && canonicalJSON(t, gotParams) != canonicalJSON(t, want) {
				t.Errorf("params = %s, want %s", canonicalJSON(t, gotParams), canonicalJSON(t, want))
			}
			if body := canonicalJSON(t, got); !strings.Contains(body, tc.want) {
				t.Errorf("decoded %s, want it to have %s", body, tc.want)
			}
		})
	}
}

// A server before 27.0 has none of these methods, and the error has to say
// which version does.
func TestS3_errors(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	for name, tc := range s3Calls() {
		for what, answer := range map[string]struct {
			result interface{}
			err    *RPCError
			want   string
		}{
			"older server": {nil, &RPCError{Code: CodeMethodNotFound, Message: "Method not found"}, "requires TrueNAS 27.0 or newer"},
			"refused":      {nil, &RPCError{Code: CodeMethodCallError, Message: "[EINVAL] nope"}, "[EINVAL] nope"},
			"bad answer":   {"not-an-object", nil, "parsing the response"},
		} {
			if what == "bad answer" && strings.HasPrefix(name, "Delete") {
				continue // a delete has nothing to decode
			}
			t.Run(name+"/"+what, func(t *testing.T) {
				c, _ := NewTestServer(t, func(_ context.Context, _ string, _ []interface{}) (interface{}, *RPCError) {
					return answer.result, answer.err
				}).NewClient(ctx)
				if _, err := tc.call(ctx, c); err == nil || !strings.Contains(err.Error(), answer.want) {
					t.Errorf("error = %v, want %q", err, answer.want)
				}
			})
		}
	}
}

func TestS3_notFoundIsRecognized(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _ := NewTestServer(t, func(_ context.Context, _ string, _ []interface{}) (interface{}, *RPCError) {
		return nil, &RPCError{Code: CodeMethodCallError, Message: "[ENOENT] None: SharingS3 7 does not exist"}
	}).NewClient(ctx)
	if _, err := c.GetS3Bucket(ctx, 7); !IsNotFound(err) {
		t.Errorf("IsNotFound(%v) = false", err)
	}
}
