package resources

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/PjSalty/terraform-provider-truenas/internal/wsclient"
)

// A plan carries the arguments of the other types as empty values. TrueNAS
// refuses an empty lag_protocol, so an update sends those of its own type only.
func TestNetworkInterfaceResource_Update_sendsItsOwnType(t *testing.T) {
	strs := func(v ...string) tftypes.Value {
		elems := make([]tftypes.Value, 0, len(v))
		for _, s := range v {
			elems = append(elems, str(s))
		}
		return tftypes.NewValue(tftypes.List{ElementType: tftypes.String}, elems)
	}
	// What the state has for an argument of another type.
	empty := map[string]tftypes.Value{
		"bridge_members": strs(), "lag_protocol": str(""), "lag_ports": strs(), "vlan_parent_interface": str(""),
	}
	for _, tc := range []struct {
		name, typ string
		args      map[string]tftypes.Value
		want      string
	}{
		{name: "br0", typ: "BRIDGE", args: map[string]tftypes.Value{"bridge_members": strs("ens4")}, want: `{"bridge_members":["ens4"],"description":"new"}`},
		{name: "br0", typ: "BRIDGE", args: nil, want: `{"bridge_members":[],"description":"new"}`},
		{
			name: "bond0", typ: "LINK_AGGREGATION",
			args: map[string]tftypes.Value{"lag_protocol": str("FAILOVER"), "lag_ports": strs("ens4", "ens5")},
			want: `{"description":"new","lag_ports":["ens4","ens5"],"lag_protocol":"FAILOVER"}`,
		},
		{
			name: "vlan5", typ: "VLAN",
			args: map[string]tftypes.Value{"vlan_parent_interface": str("ens4"), "vlan_tag": num(5), "vlan_pcp": num(0)},
			want: `{"description":"new","vlan_parent_interface":"ens4","vlan_pcp":0,"vlan_tag":5}`,
		},
		{name: "ens4", typ: "PHYSICAL", args: nil, want: `{"description":"new"}`},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			ctx := context.Background()
			var got string
			ts := wsclient.NewTestServer(t, func(_ context.Context, method string, params []interface{}) (interface{}, *wsclient.RPCError) {
				if method == "interface.update" {
					b, err := json.Marshal(params[1])
					if err != nil {
						t.Error(err)
					}
					got = string(b)
				}
				return map[string]interface{}{"id": tc.name, "name": tc.name, "type": tc.typ}, nil
			})
			c, err := ts.NewClient(ctx)
			if err != nil {
				t.Fatal(err)
			}
			r := &NetworkInterfaceResource{client: c}
			sch := schemaOf(t, ctx, r)
			vals := map[string]tftypes.Value{"id": str(tc.name), "name": str(tc.name), "type": str(tc.typ), "description": str("new"), "rollback": flag(true)}
			for k, v := range empty {
				vals[k] = v
			}
			for k, v := range tc.args {
				vals[k] = v
			}
			resp := &resource.UpdateResponse{State: primedStateV2(t, ctx, sch)}
			r.Update(ctx, resource.UpdateRequest{Plan: planFromValues(t, ctx, sch, vals), State: stateFromValues(t, ctx, sch, vals)}, resp)
			if resp.Diagnostics.HasError() {
				t.Fatal(resp.Diagnostics)
			}
			if got != tc.want {
				t.Errorf("sent %s\nwant %s", got, tc.want)
			}
		})
	}
}

// rollback is the provider's own argument. Left empty by an import, its
// default would be a change, and the first apply would commit the interface.
func TestNetworkInterfaceResource_ImportState_keepsTheRollbackDefault(t *testing.T) {
	ctx := context.Background()
	r := &NetworkInterfaceResource{}
	resp := &resource.ImportStateResponse{State: primedStateV2(t, ctx, schemaOf(t, ctx, r))}
	r.ImportState(ctx, resource.ImportStateRequest{ID: "ens4"}, resp)
	var rollback types.Bool
	resp.Diagnostics.Append(resp.State.GetAttribute(ctx, path.Root("rollback"), &rollback)...)
	if resp.Diagnostics.HasError() || !rollback.ValueBool() {
		t.Errorf("rollback = %s, %v", rollback, resp.Diagnostics)
	}
}
