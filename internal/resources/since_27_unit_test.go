package resources

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/PjSalty/terraform-provider-truenas/internal/wsclient"
)

// The settings TrueNAS 27.0 added, seen from the resource: a configured value
// is sent and stored, and an older server that has no such field leaves the
// attribute null without being asked for it.
func TestSettingsNewIn27(t *testing.T) {
	ctx := context.Background()
	unknownString := tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
	unknownBool := tftypes.NewValue(tftypes.Bool, tftypes.UnknownValue)
	cases := map[string]struct {
		build     func(*wsclient.Client) resource.Resource
		update    string
		attr      string
		plan      map[string]tftypes.Value
		value     tftypes.Value
		wire      interface{}
		unknown   tftypes.Value
		reply     map[string]interface{}
		paramsIdx int
	}{
		"mail": {
			build:  func(c *wsclient.Client) resource.Resource { return &MailConfigResource{client: c} },
			update: "mail.update", attr: "validate_certificate",
			plan:  map[string]tftypes.Value{"id": str("1"), "fromemail": str("a@example.com")},
			value: flag(false), wire: false, unknown: unknownBool,
			reply: map[string]interface{}{"id": 1, "fromemail": "a@example.com"},
		},
		"system advanced": {
			build:  func(c *wsclient.Client) resource.Resource { return &SystemAdvancedResource{client: c} },
			update: "system.advanced.update", attr: "nvidia",
			plan:  map[string]tftypes.Value{"id": str("system_advanced")},
			value: flag(true), wire: true, unknown: unknownBool,
			reply: map[string]interface{}{"id": 1},
		},
		"nvmet host": {
			build:  func(c *wsclient.Client) resource.Resource { return &NVMetHostResource{client: c} },
			update: "nvmet.host.update", attr: "description",
			plan:  map[string]tftypes.Value{"id": str("3"), "hostnqn": str("nqn.2014-08.org.example:h")},
			value: str("backup host"), wire: "backup host", unknown: unknownString,
			reply: map[string]interface{}{"id": 3, "hostnqn": "nqn.2014-08.org.example:h"}, paramsIdx: 1,
		},
		"vm": {
			build:  func(c *wsclient.Client) resource.Resource { return &VMResource{client: c} },
			update: "vm.update", attr: "video_model",
			plan:  map[string]tftypes.Value{"id": str("5"), "name": str("v"), "memory": num(512)},
			value: str("QXL"), wire: "QXL", unknown: unknownString,
			reply: map[string]interface{}{"id": 5, "name": "v", "memory": 512}, paramsIdx: 1,
		},
	}
	for name, tc := range cases {
		for _, version := range []string{"25.10.8", "27.0.0"} {
			t.Run(name+" on "+version, func(t *testing.T) {
				has := version == "27.0.0"
				var sent map[string]interface{}
				ts := wsclient.NewTestServer(t, func(_ context.Context, method string, params []interface{}) (interface{}, *wsclient.RPCError) {
					switch method {
					case "system.info":
						return map[string]interface{}{"version": version}, nil
					case tc.update:
						sent, _ = params[tc.paramsIdx].(map[string]interface{})
						reply := map[string]interface{}{}
						for k, v := range tc.reply {
							reply[k] = v
						}
						if has {
							reply[tc.attr] = sent[tc.attr]
						}
						return reply, nil
					}
					return nil, &wsclient.RPCError{Code: wsclient.CodeMethodNotFound, Message: method}
				})
				c, err := ts.NewClient(ctx)
				if err != nil {
					t.Fatal(err)
				}
				r := tc.build(c)
				sch := schemaOf(t, ctx, r)
				planned := map[string]tftypes.Value{tc.attr: tc.unknown}
				if has {
					planned[tc.attr] = tc.value
				}
				for k, v := range tc.plan {
					planned[k] = v
				}
				state := stateFromValues(t, ctx, sch, tc.plan)
				resp := &resource.UpdateResponse{State: state}
				r.Update(ctx, resource.UpdateRequest{State: state, Plan: planFromValues(t, ctx, sch, planned)}, resp)
				if resp.Diagnostics.HasError() {
					t.Fatalf("Update: %v", resp.Diagnostics)
				}

				var after map[string]tftypes.Value
				if err := resp.State.Raw.As(&after); err != nil {
					t.Fatal(err)
				}
				if !has {
					if _, ok := sent[tc.attr]; ok || !after[tc.attr].IsNull() {
						t.Errorf("sent %v, state %v, want nothing sent and null", sent[tc.attr], after[tc.attr])
					}
					return
				}
				if sent[tc.attr] != tc.wire || !after[tc.attr].Equal(tc.value) {
					t.Errorf("sent %v, state %v, want %v", sent[tc.attr], after[tc.attr], tc.wire)
				}
			})
		}
	}
}

// Destroying the mail configuration turns certificate checks back on, on a
// server that has the setting. An older one refuses the field, so it must not
// be in the request there.
func TestMailConfigResource_deleteResetsValidateCertificate(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		version string
		state   tftypes.Value
		want    interface{}
	}{
		"27.0":  {"27.0.0", flag(false), true},
		"25.10": {"25.10.8", tftypes.NewValue(tftypes.Bool, nil), nil},
	} {
		t.Run(name, func(t *testing.T) {
			var sent map[string]interface{}
			c := newWSTestClient(ctx, t, func(_ context.Context, method string, params []interface{}) (interface{}, *wsclient.RPCError) {
				if method == "system.info" {
					return map[string]interface{}{"version": tc.version}, nil
				}
				sent, _ = params[0].(map[string]interface{})
				return map[string]interface{}{"id": 1}, nil
			})
			r := &MailConfigResource{client: c}
			sch := schemaOf(t, ctx, r)
			st := stateFromValues(t, ctx, sch, map[string]tftypes.Value{"id": str("1"), "validate_certificate": tc.state})
			resp := &resource.DeleteResponse{State: st}
			r.Delete(ctx, resource.DeleteRequest{State: st}, resp)
			if resp.Diagnostics.HasError() {
				t.Fatalf("Delete: %v", resp.Diagnostics)
			}
			if sent["validate_certificate"] != tc.want {
				t.Errorf("sent %v, want %v", sent["validate_certificate"], tc.want)
			}
		})
	}
}
