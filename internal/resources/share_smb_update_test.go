package resources

import (
	"context"
	"reflect"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/PjSalty/terraform-provider-truenas/internal/wsclient"
)

func smbShareValues(ctx context.Context, t *testing.T, purpose, comment string, options types.Object) map[string]tftypes.Value {
	t.Helper()
	o, err := options.ToTerraformValue(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]tftypes.Value{
		"id": str("1"), "path": str("/mnt/tank/a"), "name": str("a"), "comment": str(comment),
		"browsable": flag(true), "readonly": flag(false), "enabled": flag(true), "access_based_share_enumeration": flag(false),
		"purpose": str(purpose), "options": o,
	}
}

// TrueNAS takes purpose and options only together, and an option missing from
// the request goes back to its default. A LEGACY_SHARE has settings that the
// resource does not manage, and those must survive every update.
func TestSMBShareResource_Update_options(t *testing.T) {
	none := smbOptsObject(t, nil)
	open := smbOptsObject(t, map[string]attr.Value{"hostsallow": strListVal(t)})
	limited := smbOptsObject(t, map[string]attr.Value{"hostsallow": strListVal(t, "10.0.0.1")})
	legacy := map[string]interface{}{
		"hostsallow": []string{}, "hostsdeny": []string{}, "recyclebin": true, "path_suffix": "%U", "guestok": true,
		"streams": true, "durablehandle": false, "shadowcopy": true, "fsrvp": true, "home": true, "acl": false, "afp": true,
		"timemachine": true, "timemachine_quota": 0, "aapl_name_mangling": false, "vuid": nil, "auxsmbconf": "a = b",
	}
	kept := map[string]interface{}{
		"hostsallow": []interface{}{}, "hostsdeny": []interface{}{}, "recyclebin": true, "path_suffix": "%U", "guestok": true,
		"streams": true, "durablehandle": false, "shadowcopy": true, "fsrvp": true, "home": true, "acl": false, "afp": true,
		"timemachine": true, "timemachine_quota": float64(0), "aapl_name_mangling": false, "auxsmbconf": "a = b",
	}
	for _, tc := range []struct {
		name                   string
		oldPurpose, newPurpose string
		oldOptions, newOptions types.Object
		wantPurpose            interface{}
		wantOptions            interface{}
	}{
		{"only the comment", "LEGACY_SHARE", "LEGACY_SHARE", open, open, nil, nil},
		{"an option of a legacy share", "LEGACY_SHARE", "LEGACY_SHARE", open, limited, "LEGACY_SHARE", map[string]interface{}{
			"hostsallow": []interface{}{"10.0.0.1"}, "recyclebin": true, "path_suffix": "%U", "guestok": true,
			"streams": true, "durablehandle": false, "shadowcopy": true, "fsrvp": true, "home": true, "acl": false, "afp": true,
			"timemachine": true, "auxsmbconf": "a = b",
		}},
		{"options that the state does not have", "LEGACY_SHARE", "LEGACY_SHARE", types.ObjectNull(smbOptionAttrTypes), types.ObjectUnknown(smbOptionAttrTypes), "LEGACY_SHARE", kept},
		{"the purpose", "LEGACY_SHARE", "DEFAULT_SHARE", open, limited, "DEFAULT_SHARE", map[string]interface{}{"hostsallow": []interface{}{"10.0.0.1"}}},
		{"the purpose, without options", "LEGACY_SHARE", "DEFAULT_SHARE", none, types.ObjectUnknown(smbOptionAttrTypes), "DEFAULT_SHARE", map[string]interface{}{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			answer := map[string]interface{}{"id": 1, "path": "/mnt/tank/a", "name": "a", "purpose": tc.newPurpose, "options": legacy}
			sent, _ := sentOnUpdate(t, "sharing.smb.update", answer,
				func(c *wsclient.Client) resource.Resource { return &SMBShareResource{client: c} },
				smbShareValues(t.Context(), t, tc.oldPurpose, "old", tc.oldOptions), smbShareValues(t.Context(), t, tc.newPurpose, "new", tc.newOptions))
			if sent["comment"] != "new" {
				t.Errorf("comment: sent %v", sent["comment"])
			}
			if !reflect.DeepEqual(sent["purpose"], tc.wantPurpose) {
				t.Errorf("purpose: sent %v, want %v", sent["purpose"], tc.wantPurpose)
			}
			if !reflect.DeepEqual(sent["options"], tc.wantOptions) {
				t.Errorf("options: sent %v, want %v", sent["options"], tc.wantOptions)
			}
		})
	}
}

// Without the present options, the update would reset what it does not send.
func TestSMBShareResource_Update_stopsWithoutPresentOptions(t *testing.T) {
	ctx := context.Background()
	wrote := false
	c := newWSTestClient(ctx, t, func(_ context.Context, method string, _ []interface{}) (interface{}, *wsclient.RPCError) {
		wrote = wrote || method == "sharing.smb.update"
		return nil, &wsclient.RPCError{Code: -32001, Message: "no"}
	})
	r := &SMBShareResource{client: c}
	sch := schemaOf(t, ctx, r)
	state := smbShareValues(ctx, t, "LEGACY_SHARE", "", smbOptsObject(t, nil))
	plan := smbShareValues(ctx, t, "LEGACY_SHARE", "", smbOptsObject(t, map[string]attr.Value{"hostsallow": strListVal(t, "10.0.0.1")}))
	resp := &resource.UpdateResponse{State: primedStateV2(t, ctx, sch)}
	r.Update(ctx, resource.UpdateRequest{Plan: planFromValues(t, ctx, sch, plan), State: stateFromValues(t, ctx, sch, state)}, resp)
	if !resp.Diagnostics.HasError() || wrote {
		t.Errorf("error: %v, update sent: %v", resp.Diagnostics, wrote)
	}
}

// TrueNAS refuses options without a purpose.
func TestSMBShareResource_Create_optionsWithoutPurpose(t *testing.T) {
	ctx := context.Background()
	var purpose interface{}
	c := newWSTestClient(ctx, t, func(_ context.Context, method string, params []interface{}) (interface{}, *wsclient.RPCError) {
		if method == "sharing.smb.create" {
			purpose = params[0].(map[string]interface{})["purpose"]
		}
		return map[string]interface{}{"id": 1, "path": "/mnt/tank/a", "name": "a", "purpose": "DEFAULT_SHARE"}, nil
	})
	r := &SMBShareResource{client: c}
	sch := schemaOf(t, ctx, r)
	vals := smbShareValues(ctx, t, "", "", smbOptsObject(t, map[string]attr.Value{"hostsallow": strListVal(t, "10.0.0.1")}))
	vals["purpose"] = unknownOf(tftypes.String)
	resp := &resource.CreateResponse{State: primedStateV2(t, ctx, sch)}
	r.Create(ctx, resource.CreateRequest{Plan: planFromValues(t, ctx, sch, vals)}, resp)
	if resp.Diagnostics.HasError() || purpose != "DEFAULT_SHARE" {
		t.Errorf("sent the purpose %v (%v)", purpose, resp.Diagnostics)
	}
}

// A new purpose takes over the options it has in common with the old one. The
// others are refused by TrueNAS, so they must not be planned.
func TestSMBShareResource_ModifyPlan_purpose(t *testing.T) {
	ctx := context.Background()
	r := &SMBShareResource{}
	sch := schemaOf(t, ctx, r)
	old := map[string]attr.Value{
		"hostsallow": strListVal(t, "10.0.0.1"), "hostsdeny": strListVal(t), "aapl_name_mangling": types.BoolValue(false),
		"timemachine_quota": types.Int64Value(5), "vuid": types.StringValue("v"),
	}
	plannedOptions := func(t *testing.T, purpose string, configured map[string]attr.Value) map[string]attr.Value {
		t.Helper()
		planned := map[string]attr.Value{}
		for _, m := range []map[string]attr.Value{old, configured} {
			for k, v := range m {
				planned[k] = v
			}
		}
		config := types.ObjectNull(smbOptionAttrTypes)
		if configured != nil {
			config = smbOptsObject(t, configured)
		}
		plan := planFromValues(t, ctx, sch, smbShareValues(ctx, t, purpose, "", smbOptsObject(t, planned)))
		resp := &resource.ModifyPlanResponse{Plan: plan}
		r.ModifyPlan(ctx, resource.ModifyPlanRequest{
			Config: tfsdk.Config(planFromValues(t, ctx, sch, smbShareValues(ctx, t, purpose, "", config))),
			Plan:   plan,
			State:  stateFromValues(t, ctx, sch, smbShareValues(ctx, t, "LEGACY_SHARE", "", smbOptsObject(t, old))),
		}, resp)
		var got types.Object
		resp.Diagnostics.Append(resp.Plan.GetAttribute(ctx, path.Root("options"), &got)...)
		if resp.Diagnostics.HasError() {
			t.Fatal(resp.Diagnostics)
		}
		return got.Attributes()
	}
	for _, tc := range []struct {
		purpose    string
		configured map[string]attr.Value
		want       map[string]string
	}{
		{"LEGACY_SHARE", nil, map[string]string{"timemachine_quota": "5", "aapl_name_mangling": "false", "auto_quota": "<null>"}},
		{"PRIVATE_DATASETS_SHARE", nil, map[string]string{
			"hostsallow": `["10.0.0.1"]`, "aapl_name_mangling": "false", // in both
			"timemachine_quota": "<unknown>", "vuid": "<unknown>", // only in the old one
			"auto_quota": "<unknown>", "dataset_naming_schema": "<unknown>", // only in the new one
		}},
		{"PRIVATE_DATASETS_SHARE", map[string]attr.Value{"auto_quota": types.Int64Value(7)}, map[string]string{"auto_quota": "7", "timemachine_quota": "<unknown>"}},
		{"EXTERNAL_SHARE", nil, map[string]string{"hostsallow": "<unknown>"}},
		{"FCP_SHARE", nil, map[string]string{"aapl_name_mangling": "<unknown>", "hostsallow": `["10.0.0.1"]`}},
	} {
		got := plannedOptions(t, tc.purpose, tc.configured)
		for name, want := range tc.want {
			if got[name].String() != want {
				t.Errorf("%s, configured %v: %s is planned as %s, want %s", tc.purpose, tc.configured, name, got[name], want)
			}
		}
	}
}
