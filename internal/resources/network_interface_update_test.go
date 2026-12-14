package resources

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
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

// An alias that leaves out its type gets the one of its address. The type in
// the state belongs to whatever address was at that position before.
func TestNetworkInterfaceResource_aliasTypeComesFromTheAddress(t *testing.T) {
	ctx := context.Background()
	sch := schemaOf(t, ctx, &NetworkInterfaceResource{}).Schema
	object := aliasObjectType().TerraformType(ctx)
	alias := func(kind, address tftypes.Value) tftypes.Value {
		return tftypes.NewValue(tftypes.List{ElementType: object}, []tftypes.Value{
			tftypes.NewValue(object, map[string]tftypes.Value{"type": kind, "address": address, "netmask": num(24)}),
		})
	}
	absent, unknown := tftypes.NewValue(tftypes.String, nil), tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
	for _, tc := range []struct {
		name          string
		kind, address tftypes.Value
		want          types.String
		sent          string
	}{
		{"IPv4", absent, str("192.0.2.1"), types.StringValue("INET"), "INET"},
		{"IPv6", absent, str("2001:db8::1"), types.StringValue("INET6"), "INET6"},
		{"given", str("INET6"), str("192.0.2.1"), types.StringValue("INET6"), "INET6"},
		{"address not known yet", absent, unknown, types.StringUnknown(), "INET"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			planned := tc.kind
			if planned.IsNull() {
				planned = unknown
			}
			plan := tfsdk.Plan{Schema: sch, Raw: planFromValues(t, ctx, schemaOf(t, ctx, &NetworkInterfaceResource{}), map[string]tftypes.Value{"aliases": alias(planned, tc.address)}).Raw}
			at := path.Root("aliases").AtListIndex(0).AtName("type")
			req := planmodifier.StringRequest{Path: at, Plan: plan, ConfigValue: types.StringValue("")}
			if tc.kind.IsNull() {
				req.ConfigValue = types.StringNull()
			}
			resp := &planmodifier.StringResponse{}
			if diags := plan.GetAttribute(ctx, at, &resp.PlanValue); diags.HasError() {
				t.Fatal(diags)
			}
			nested := sch.Attributes["aliases"].(schema.ListNestedAttribute).NestedObject.Attributes["type"].(schema.StringAttribute)
			for _, m := range nested.PlanModifiers {
				m.PlanModifyString(ctx, req, resp)
			}
			if resp.Diagnostics.HasError() || !resp.PlanValue.Equal(tc.want) {
				t.Errorf("planned %s, want %s (%v)", resp.PlanValue, tc.want, resp.Diagnostics)
			}
			var list types.List
			if diags := plan.GetAttribute(ctx, path.Root("aliases"), &list); diags.HasError() {
				t.Fatal(diags)
			}
			var diags diag.Diagnostics
			if got, _ := aliasesFromList(ctx, list, &diags); len(got) != 1 || got[0].Type != tc.sent {
				t.Errorf("sent %+v, want the type %s", got, tc.sent)
			}
		})
	}
	m := addressFamily{}
	if m.Description(ctx) == "" || m.MarkdownDescription(ctx) != m.Description(ctx) {
		t.Error("the plan modifier does not describe itself")
	}
}
