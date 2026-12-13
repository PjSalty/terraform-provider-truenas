package planmodifiers_test

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/PjSalty/terraform-provider-truenas/internal/planmodifiers"
)

func TestChanged(t *testing.T) {
	a, b, empty := types.StringValue("a"), types.StringValue("b"), types.StringValue("")
	for _, tc := range []struct {
		name          string
		before, after attr.Value
		want          bool
	}{
		{"another value", a, b, true},
		{"the same value", a, a, false},
		{"missing, as after an import", types.StringNull(), a, false},
		{"empty, as after an import", empty, a, false},
		{"taken out of the configuration", a, types.StringNull(), false},
		{"emptied in the configuration", a, empty, false},
		{"not known yet", a, types.StringUnknown(), true},
		{"not known yet, after an import", types.StringNull(), types.StringUnknown(), false},
		{"false to true", types.BoolValue(false), types.BoolValue(true), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := planmodifiers.Changed(tc.before, tc.after); got != tc.want {
				t.Errorf("Changed(%s, %s) = %v, want %v", tc.before, tc.after, got, tc.want)
			}
		})
	}
}

func TestRequiresReplaceIfChanged(t *testing.T) {
	ctx := context.Background()
	m := planmodifiers.RequiresReplaceIfChanged()
	if m.Description(ctx) == "" || m.MarkdownDescription(ctx) != m.Description(ctx) {
		t.Errorf("descriptions %q and %q, want the same text", m.Description(ctx), m.MarkdownDescription(ctx))
	}

	object := func(n string) types.Object {
		return types.ObjectValueMust(map[string]attr.Type{"name": types.StringType}, map[string]attr.Value{"name": types.StringValue(n)})
	}
	mapping := func(n int64) types.Map {
		return types.MapValueMust(types.Int64Type, map[string]attr.Value{"a": types.Int64Value(n)})
	}
	// Each entry plans a change to the value 2 from the value 1, or from none.
	for name, replaces := range map[string]func(known bool) bool{
		"bool": func(known bool) bool {
			req, resp := planmodifier.BoolRequest{StateValue: types.BoolNull(), PlanValue: types.BoolValue(true)}, &planmodifier.BoolResponse{}
			if known {
				req.StateValue = types.BoolValue(false)
			}
			m.PlanModifyBool(ctx, req, resp)
			return resp.RequiresReplace
		},
		"int64": func(known bool) bool {
			req, resp := planmodifier.Int64Request{StateValue: types.Int64Null(), PlanValue: types.Int64Value(2)}, &planmodifier.Int64Response{}
			if known {
				req.StateValue = types.Int64Value(1)
			}
			m.PlanModifyInt64(ctx, req, resp)
			return resp.RequiresReplace
		},
		"map": func(known bool) bool {
			req, resp := planmodifier.MapRequest{StateValue: types.MapNull(types.Int64Type), PlanValue: mapping(2)}, &planmodifier.MapResponse{}
			if known {
				req.StateValue = mapping(1)
			}
			m.PlanModifyMap(ctx, req, resp)
			return resp.RequiresReplace
		},
		"object": func(known bool) bool {
			req, resp := planmodifier.ObjectRequest{StateValue: types.ObjectNull(object("2").AttributeTypes(ctx)), PlanValue: object("2")}, &planmodifier.ObjectResponse{}
			if known {
				req.StateValue = object("1")
			}
			m.PlanModifyObject(ctx, req, resp)
			return resp.RequiresReplace
		},
		"string": func(known bool) bool {
			req, resp := planmodifier.StringRequest{StateValue: types.StringNull(), PlanValue: types.StringValue("2")}, &planmodifier.StringResponse{}
			if known {
				req.StateValue = types.StringValue("1")
			}
			m.PlanModifyString(ctx, req, resp)
			return resp.RequiresReplace
		},
	} {
		if !replaces(true) {
			t.Errorf("%s: a changed value does not replace", name)
		}
		if replaces(false) {
			t.Errorf("%s: a value that is missing from state replaces", name)
		}
	}
}
