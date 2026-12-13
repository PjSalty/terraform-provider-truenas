package resources

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/PjSalty/terraform-provider-truenas/internal/wsclient"
)

// Removing the portal groups from a target, or writing an empty list, has to
// reach TrueNAS as an empty list. What was planned has to come back too: null
// for a removed attribute, an empty list for an empty one.
func TestISCSITargetResource_Update_ClearsGroups(t *testing.T) {
	ctx := context.Background()
	cases := map[string]struct {
		groups   tftypes.Value
		wantNull bool
	}{
		"removed": {tftypes.NewValue(tftypes.List{ElementType: iscsiGroupObjType()}, nil), true},
		"emptied": {iscsiGroupList(), false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var sent map[string]interface{}
			ts := wsclient.NewTestServer(t, func(_ context.Context, method string, params []interface{}) (interface{}, *wsclient.RPCError) {
				if method != "iscsi.target.update" {
					return nil, &wsclient.RPCError{Code: wsclient.CodeMethodNotFound, Message: method}
				}
				sent, _ = params[1].(map[string]interface{})
				return map[string]interface{}{"id": 4, "name": "t", "mode": "ISCSI", "groups": []interface{}{}}, nil
			})
			c, err := ts.NewClient(ctx)
			if err != nil {
				t.Fatal(err)
			}
			r := &ISCSITargetResource{client: c}
			sch := schemaOf(t, ctx, r)
			values := func(groups tftypes.Value) map[string]tftypes.Value {
				return map[string]tftypes.Value{"id": str("4"), "name": str("t"), "mode": str("ISCSI"), "groups": groups}
			}
			state := stateFromValues(t, ctx, sch, values(iscsiGroupList(iscsiGroupValue(1, 1, "NONE", 0))))
			resp := &resource.UpdateResponse{State: state}
			r.Update(ctx, resource.UpdateRequest{State: state, Plan: planFromValues(t, ctx, sch, values(tc.groups))}, resp)
			if resp.Diagnostics.HasError() {
				t.Fatalf("Update: %v", resp.Diagnostics)
			}
			if got, ok := sent["groups"].([]interface{}); !ok || len(got) != 0 {
				t.Errorf("sent groups %v, want []", sent["groups"])
			}
			var after ISCSITargetResourceModel
			resp.State.Get(ctx, &after)
			if after.Groups.IsNull() != tc.wantNull || len(after.Groups.Elements()) != 0 {
				t.Errorf("state has groups %v, want null=%v and no elements", after.Groups, tc.wantNull)
			}
		})
	}
}
