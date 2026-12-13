package resources

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// securityUnset is a plan with nothing configured: TrueNAS decides.
var securityUnset = map[string]tftypes.Value{
	"enable_fips": unknownOf(tftypes.Bool), "enable_gpos_stig": unknownOf(tftypes.Bool), "require_nts": unknownOf(tftypes.Bool),
	"min_password_age": unknownOf(tftypes.Number), "max_password_age": unknownOf(tftypes.Number),
	"password_complexity_ruleset": unknownOf(tftypes.Set{ElementType: tftypes.String}),
	"min_password_length":         unknownOf(tftypes.Number), "password_history_length": unknownOf(tftypes.Number),
}

func TestSystemSecurityResource_requests(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		plan map[string]tftypes.Value
		want string
	}{
		"nothing configured, nothing sent": {nil, `{}`},
		"one setting leaves the others":    {map[string]tftypes.Value{"require_nts": flag(true)}, `{"require_nts":true}`},
		"rules": {
			map[string]tftypes.Value{
				"enable_fips": flag(true), "enable_gpos_stig": flag(true), "min_password_age": num(1), "max_password_age": num(60),
				"password_complexity_ruleset": strSet("UPPER", "LOWER"), "min_password_length": num(15), "password_history_length": num(5),
			},
			`{"enable_fips":true,"enable_gpos_stig":true,"max_password_age":60,"min_password_age":1,"min_password_length":15,` +
				`"password_complexity_ruleset":{"$set":["LOWER","UPPER"]},"password_history_length":5}`,
		},
		"zero and empty remove a rule": {
			map[string]tftypes.Value{
				"min_password_age": num(0), "max_password_age": num(0), "password_complexity_ruleset": strSet(),
				"min_password_length": num(0), "password_history_length": num(0),
			},
			`{"max_password_age":null,"min_password_age":null,"min_password_length":null,` +
				`"password_complexity_ruleset":{"$set":[]},"password_history_length":null}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			srv := newTimeServer("27.0.0")
			r := &SystemSecurityResource{client: newWSTestClient(ctx, t, srv.handle)}
			sch := schemaOf(t, ctx, r)
			plan := tfsdk.Plan{Schema: sch.Schema, Raw: rawFromValues(t, ctx, sch, changed(securityUnset, tc.plan))}
			empty := tfsdk.State{Schema: sch.Schema, Raw: rawFromValues(t, ctx, sch, nil)}

			created := &resource.CreateResponse{State: empty}
			r.Create(ctx, resource.CreateRequest{Plan: plan}, created)
			if created.Diagnostics.HasError() || srv.body != tc.want {
				t.Errorf("Create sent %s\nwant %s\n%v", srv.body, tc.want, created.Diagnostics)
			}
			srv.body = ""
			updated := &resource.UpdateResponse{State: created.State}
			r.Update(ctx, resource.UpdateRequest{Plan: plan, State: created.State}, updated)
			if updated.Diagnostics.HasError() || srv.body != tc.want {
				t.Errorf("Update sent %s\nwant %s\n%v", srv.body, tc.want, updated.Diagnostics)
			}

			// Every configured value has to be in state as it was planned,
			// and nothing may stay unknown.
			read := &resource.ReadResponse{State: updated.State}
			r.Read(ctx, resource.ReadRequest{State: updated.State}, read)
			var values map[string]tftypes.Value
			if err := read.State.Raw.As(&values); err != nil || read.Diagnostics.HasError() {
				t.Fatalf("Read: %v %v", err, read.Diagnostics)
			}
			for attribute, want := range tc.plan {
				if !values[attribute].Equal(want) {
					t.Errorf("%s = %s, want %s", attribute, values[attribute], want)
				}
			}
			if !read.State.Raw.IsFullyKnown() || !values["id"].Equal(str("system_security")) {
				t.Errorf("state = %s", read.State.Raw)
			}
		})
	}
}

// 25.10 has no require_nts: it reads as null, is never sent, and asking for it
// says which version is needed.
func TestSystemSecurityResource_olderServer(t *testing.T) {
	ctx := context.Background()
	srv := newTimeServer("25.10.8")
	r := &SystemSecurityResource{client: newWSTestClient(ctx, t, srv.handle)}
	sch := schemaOf(t, ctx, r)
	empty := tfsdk.State{Schema: sch.Schema, Raw: rawFromValues(t, ctx, sch, nil)}

	created := &resource.CreateResponse{State: empty}
	r.Create(ctx, resource.CreateRequest{Plan: tfsdk.Plan{Schema: sch.Schema,
		Raw: rawFromValues(t, ctx, sch, changed(securityUnset, map[string]tftypes.Value{"enable_fips": flag(false)}))}}, created)
	var got SystemSecurityResourceModel
	created.Diagnostics.Append(created.State.Get(ctx, &got)...)
	if created.Diagnostics.HasError() || !got.RequireNTS.IsNull() || srv.body != `{"enable_fips":false}` {
		t.Errorf("sent %s, require_nts = %s, %v", srv.body, got.RequireNTS, created.Diagnostics)
	}

	refused := &resource.CreateResponse{State: empty}
	r.Create(ctx, resource.CreateRequest{Plan: tfsdk.Plan{Schema: sch.Schema,
		Raw: rawFromValues(t, ctx, sch, changed(securityUnset, map[string]tftypes.Value{"require_nts": flag(true)}))}}, refused)
	if !refused.Diagnostics.HasError() || !strings.Contains(refused.Diagnostics[0].Detail(), "require_nts requires TrueNAS 27.0") {
		t.Errorf("require_nts on 25.10: %v", refused.Diagnostics)
	}
}

// Destroying the resource lets the last server with NTS be deleted, and
// changes nothing else.
func TestSystemSecurityResource_delete(t *testing.T) {
	ctx := context.Background()
	srv := newTimeServer("27.0.0")
	r := &SystemSecurityResource{client: newWSTestClient(ctx, t, srv.handle)}
	sch := schemaOf(t, ctx, r)

	for requireNTS, want := range map[bool]string{true: `{"require_nts":false}`, false: ""} {
		srv.body = ""
		state := tfsdk.State{Schema: sch.Schema, Raw: rawFromValues(t, ctx, sch, map[string]tftypes.Value{
			"id": str("system_security"), "enable_fips": flag(true), "require_nts": flag(requireNTS), "min_password_length": num(15),
		})}
		resp := &resource.DeleteResponse{State: state}
		r.Delete(ctx, resource.DeleteRequest{State: state}, resp)
		if resp.Diagnostics.HasError() || srv.body != want {
			t.Errorf("with require_nts = %t Delete sent %q, want %q; %v", requireNTS, srv.body, want, resp.Diagnostics)
		}
	}
	if !slices.Contains(srv.calls, "system.security.update") {
		t.Error("Delete never reached the server")
	}
}

func TestSystemSecurityResource_errorsSurface(t *testing.T) {
	ctx := context.Background()
	srv := newTimeServer("27.0.0")
	srv.refuse = true
	r := &SystemSecurityResource{client: newWSTestClient(ctx, t, srv.handle)}
	sch := schemaOf(t, ctx, r)
	nullRule := tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, []tftypes.Value{tftypes.NewValue(tftypes.String, nil)})

	for what, tc := range map[string]struct {
		raw tftypes.Value
		// requestOnly: only Create and Update look at this part of the plan.
		requestOnly bool
	}{
		"refused by the server": {raw: rawFromValues(t, ctx, sch, map[string]tftypes.Value{"require_nts": flag(true)})},
		"undecodable":           {raw: tftypes.NewValue(tftypes.String, "not-an-object")},
		"null in the ruleset":   {raw: rawFromValues(t, ctx, sch, map[string]tftypes.Value{"password_complexity_ruleset": nullRule}), requestOnly: true},
	} {
		t.Run(what, func(t *testing.T) {
			state := tfsdk.State{Schema: sch.Schema, Raw: tc.raw}
			plan := tfsdk.Plan{Schema: sch.Schema, Raw: tc.raw}
			before := len(srv.calls)
			created := &resource.CreateResponse{State: state}
			r.Create(ctx, resource.CreateRequest{Plan: plan}, created)
			updated := &resource.UpdateResponse{State: state}
			r.Update(ctx, resource.UpdateRequest{Plan: plan, State: state}, updated)
			if !created.Diagnostics.HasError() || !updated.Diagnostics.HasError() {
				t.Errorf("Create: %v, Update: %v", created.Diagnostics, updated.Diagnostics)
			}
			if tc.requestOnly {
				if len(srv.calls) != before {
					t.Errorf("a plan that cannot be converted was sent: %v", srv.calls[before:])
				}
				return
			}
			read := &resource.ReadResponse{State: state}
			r.Read(ctx, resource.ReadRequest{State: state}, read)
			deleted := &resource.DeleteResponse{State: state}
			r.Delete(ctx, resource.DeleteRequest{State: state}, deleted)
			if !read.Diagnostics.HasError() || !deleted.Diagnostics.HasError() {
				t.Errorf("Read: %v, Delete: %v", read.Diagnostics, deleted.Diagnostics)
			}
		})
	}
}

func TestSystemSecurityResource_importID(t *testing.T) {
	ctx := context.Background()
	r := &SystemSecurityResource{}
	sch := schemaOf(t, ctx, r)
	for id, ok := range map[string]bool{"system_security": true, "1": false} {
		resp := &resource.ImportStateResponse{State: tfsdk.State{Schema: sch.Schema, Raw: rawFromValues(t, ctx, sch, nil)}}
		r.ImportState(ctx, resource.ImportStateRequest{ID: id}, resp)
		if resp.Diagnostics.HasError() == ok {
			t.Errorf("import %q: %v", id, resp.Diagnostics)
		}
	}
}

func TestSystemSecurityResource_destroyWarns(t *testing.T) {
	ctx := context.Background()
	r := &SystemSecurityResource{}
	sch := schemaOf(t, ctx, r)
	gone := tfsdk.Plan{Schema: sch.Schema, Raw: tftypes.NewValue(sch.Schema.Type().TerraformType(ctx), nil)}

	for requireNTS, want := range map[bool]int{true: 1, false: 0} {
		resp := &resource.ModifyPlanResponse{Plan: gone}
		r.ModifyPlan(ctx, resource.ModifyPlanRequest{Plan: gone, State: tfsdk.State{Schema: sch.Schema,
			Raw: rawFromValues(t, ctx, sch, map[string]tftypes.Value{"require_nts": flag(requireNTS)})}}, resp)
		if resp.Diagnostics.HasError() || resp.Diagnostics.WarningsCount() != want {
			t.Errorf("with require_nts = %t the plan says %v, want %d warnings", requireNTS, resp.Diagnostics, want)
		}
	}
}
