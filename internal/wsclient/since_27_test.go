package wsclient

import (
	"context"
	"strings"
	"testing"

	"github.com/PjSalty/terraform-provider-truenas/internal/types"
)

// The arguments TrueNAS 27.0 added must reach a 27.0 server, and must stop
// before the call on an older one, whose API rejects the whole request.
func TestArgumentsNewIn27(t *testing.T) {
	yes, text := true, "VIRTIO"
	cases := []struct {
		name, method, key string
		call              func(context.Context, *Client) error
	}{
		{"mail", "mail.update", "validate_certificate", func(ctx context.Context, c *Client) error {
			_, err := c.UpdateMailConfig(ctx, &types.MailConfigUpdateRequest{ValidateCertificate: &yes})
			return err
		}},
		{"system advanced", "system.advanced.update", "nvidia", func(ctx context.Context, c *Client) error {
			_, err := c.UpdateSystemAdvanced(ctx, &types.SystemAdvancedUpdateRequest{Nvidia: &yes})
			return err
		}},
		{"nvmet host create", "nvmet.host.create", "description", func(ctx context.Context, c *Client) error {
			_, err := c.CreateNVMetHost(ctx, &types.NVMetHostCreateRequest{Description: &text})
			return err
		}},
		{"nvmet host update", "nvmet.host.update", "description", func(ctx context.Context, c *Client) error {
			_, err := c.UpdateNVMetHost(ctx, 1, &types.NVMetHostUpdateRequest{Description: &text})
			return err
		}},
		{"vm create", "vm.create", "video_model", func(ctx context.Context, c *Client) error {
			_, err := c.CreateVM(ctx, &types.VMCreateRequest{VideoModel: &text})
			return err
		}},
		{"vm update", "vm.update", "video_model", func(ctx context.Context, c *Client) error {
			_, err := c.UpdateVM(ctx, 1, &types.VMUpdateRequest{VideoModel: &text})
			return err
		}},
	}
	for _, tc := range cases {
		for _, version := range []string{"25.10.8", "27.0.0"} {
			t.Run(tc.name+" on "+version, func(t *testing.T) {
				ctx := context.Background()
				var sent map[string]interface{}
				ts := NewTestServer(t, func(_ context.Context, method string, params []interface{}) (interface{}, *RPCError) {
					if method == "system.info" {
						return map[string]interface{}{"version": version}, nil
					}
					if method != tc.method {
						return nil, &RPCError{Code: CodeMethodNotFound, Message: method}
					}
					sent, _ = params[len(params)-1].(map[string]interface{})
					return map[string]interface{}{"id": 1}, nil
				})
				c, err := ts.NewClient(ctx)
				if err != nil {
					t.Fatal(err)
				}
				err = tc.call(ctx, c)
				if version == "27.0.0" {
					if _, ok := sent[tc.key]; err != nil || !ok {
						t.Fatalf("err %v, sent %v, want %s in it", err, sent, tc.key)
					}
					return
				}
				want := tc.key + " requires TrueNAS 27.0 or newer; this server reports 25.10.8"
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("err %v, want %q", err, want)
				}
				if sent != nil {
					t.Errorf("%s was called with %v", tc.method, sent)
				}
			})
		}
	}
}

func TestRequire27_unknownVersion(t *testing.T) {
	ctx := context.Background()
	ts := NewTestServer(t, func(context.Context, string, []interface{}) (interface{}, *RPCError) {
		return nil, &RPCError{Code: CodeInternalError, Message: "boom"}
	})
	c, err := ts.NewClient(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.require27(ctx, "nvidia"); err == nil || !strings.Contains(err.Error(), "determining TrueNAS version") {
		t.Errorf("got %v, want the failed version check", err)
	}
}
