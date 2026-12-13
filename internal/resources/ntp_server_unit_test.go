package resources

import (
	"context"
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/PjSalty/terraform-provider-truenas/internal/wsclient"
)

// timeServer stands in for the time servers and the security settings of a
// TrueNAS. It refuses what the real one refuses: a key its version does not
// know, a plain list for a set, and deleting the last server with NTS while the
// settings require it.
type timeServer struct {
	version  string
	ntp      map[string]interface{} // nil once deleted
	security map[string]interface{}
	body     string // the last request body
	calls    []string
	refuse   bool
}

func newTimeServer(version string) *timeServer {
	s := &timeServer{
		version: version,
		ntp: map[string]interface{}{
			"id": 4, "address": "ntp.example.com", "burst": false, "iburst": true, "prefer": false,
			"minpoll": 6, "maxpoll": 10,
		},
		security: map[string]interface{}{
			"id": 1, "enable_fips": false, "enable_gpos_stig": false, "min_password_age": nil,
			"max_password_age": nil, "password_complexity_ruleset": map[string]interface{}{"$set": []interface{}{}}, "min_password_length": nil,
			"password_history_length": nil,
		},
	}
	if version == "27.0.0" {
		s.ntp["nts"] = false
		s.security["require_nts"] = false
	}
	return s
}

func (s *timeServer) handle(_ context.Context, method string, params []interface{}) (interface{}, *wsclient.RPCError) {
	refused := func(message string) (interface{}, *wsclient.RPCError) {
		return nil, &wsclient.RPCError{Code: wsclient.CodeMethodCallError, Message: message}
	}
	store := func(record map[string]interface{}) *wsclient.RPCError {
		body, _ := params[len(params)-1].(map[string]interface{})
		b, _ := json.Marshal(body)
		s.body = string(b)
		for key, value := range body {
			if _, known := record[key]; !known && key != "force" {
				return &wsclient.RPCError{Code: wsclient.CodeMethodCallError, Message: "[EINVAL] " + key + ": Extra inputs are not permitted"}
			}
			if _, isSet := record[key].(map[string]interface{}); isSet {
				if _, ok := value.(map[string]interface{}); !ok {
					return &wsclient.RPCError{Code: wsclient.CodeMethodCallError, Message: "[EINVAL] " + key + ": Input should be a valid set"}
				}
			}
			if key != "force" {
				record[key] = value
			}
		}
		return nil
	}

	switch method {
	case "system.info":
		return map[string]interface{}{"version": "TrueNAS-" + s.version}, nil
	case "core.get_jobs":
		return []interface{}{map[string]interface{}{"id": 9, "state": "SUCCESS", "result": maps.Clone(s.security)}}, nil
	}
	s.calls = append(s.calls, method)
	if s.refuse {
		return refused("[EINVAL] nope")
	}
	switch method {
	case "system.ntpserver.get_instance":
		if s.ntp == nil {
			return refused("[ENOENT] None: NTP server 4 does not exist")
		}
		return maps.Clone(s.ntp), nil
	case "system.ntpserver.create", "system.ntpserver.update":
		if err := store(s.ntp); err != nil {
			return nil, err
		}
		return maps.Clone(s.ntp), nil
	case "system.ntpserver.delete":
		if s.ntp == nil {
			return refused("[ENOENT] None: NTP server 4 does not exist")
		}
		if s.ntp["nts"] == true && s.security["require_nts"] == true {
			return refused("[EFAULT] The last NTS server cannot be deleted")
		}
		s.ntp = nil
		return true, nil
	case "system.security.config":
		return maps.Clone(s.security), nil
	case "system.security.update":
		if err := store(s.security); err != nil {
			return nil, err
		}
		return 9, nil
	}
	return refused("no such method " + method)
}

var ntpServerPlan = map[string]tftypes.Value{
	"address": str("ntp.example.com"), "burst": flag(false), "iburst": flag(true), "prefer": flag(false),
	"minpoll": num(6), "maxpoll": num(10), "nts": flag(false), "force": flag(false),
}

func changed(base, changes map[string]tftypes.Value) map[string]tftypes.Value {
	out := maps.Clone(base)
	maps.Copy(out, changes)
	return out
}

func TestNTPServerResource_lifecycle(t *testing.T) {
	ctx := context.Background()
	srv := newTimeServer("27.0.0")
	r := &NTPServerResource{client: newWSTestClient(ctx, t, srv.handle)}
	sch := schemaOf(t, ctx, r)
	raw := func(vals map[string]tftypes.Value) tftypes.Value { return rawFromValues(t, ctx, sch, vals) }

	created := &resource.CreateResponse{State: tfsdk.State{Schema: sch.Schema, Raw: raw(ntpServerPlan)}}
	r.Create(ctx, resource.CreateRequest{Plan: tfsdk.Plan{Schema: sch.Schema, Raw: raw(changed(ntpServerPlan,
		map[string]tftypes.Value{"nts": flag(true), "force": flag(true), "prefer": flag(true), "burst": flag(true), "iburst": flag(false)}))}}, created)
	if created.Diagnostics.HasError() {
		t.Fatalf("Create: %v", created.Diagnostics)
	}
	const want = `{"address":"ntp.example.com","burst":true,"force":true,"iburst":false,"maxpoll":10,"minpoll":6,"nts":true,"prefer":true}`
	if srv.body != want {
		t.Errorf("Create sent %s\nwant %s", srv.body, want)
	}

	// Force is not stored by TrueNAS, so a read must keep what state has.
	read := &resource.ReadResponse{State: created.State}
	r.Read(ctx, resource.ReadRequest{State: created.State}, read)
	var got NTPServerResourceModel
	read.Diagnostics.Append(read.State.Get(ctx, &got)...)
	if read.Diagnostics.HasError() {
		t.Fatalf("Read: %v", read.Diagnostics)
	}
	if got.ID.ValueString() != "4" || !got.NTS.ValueBool() || !got.Force.ValueBool() || !got.Prefer.ValueBool() ||
		!got.Burst.ValueBool() || got.IBurst.ValueBool() || got.MinPoll.ValueInt64() != 6 || got.MaxPoll.ValueInt64() != 10 {
		t.Errorf("Read gave %+v", got)
	}

	// Turning NTS off has to reach the server, not be left out.
	updated := &resource.UpdateResponse{State: read.State}
	r.Update(ctx, resource.UpdateRequest{State: read.State, Plan: tfsdk.Plan{Schema: sch.Schema, Raw: raw(changed(ntpServerPlan,
		map[string]tftypes.Value{"id": str("4"), "minpoll": num(4), "maxpoll": num(12)}))}}, updated)
	if updated.Diagnostics.HasError() {
		t.Fatalf("Update: %v", updated.Diagnostics)
	}
	const wantUpdate = `{"address":"ntp.example.com","burst":false,"force":false,"iburst":true,"maxpoll":12,"minpoll":4,"nts":false,"prefer":false}`
	if srv.body != wantUpdate {
		t.Errorf("Update sent %s\nwant %s", srv.body, wantUpdate)
	}

	for _, what := range []string{"delete", "delete again"} {
		deleted := &resource.DeleteResponse{State: updated.State}
		r.Delete(ctx, resource.DeleteRequest{State: updated.State}, deleted)
		if deleted.Diagnostics.HasError() {
			t.Errorf("%s: %v", what, deleted.Diagnostics)
		}
	}
	gone := &resource.ReadResponse{State: updated.State}
	r.Read(ctx, resource.ReadRequest{State: updated.State}, gone)
	if gone.Diagnostics.HasError() || !gone.State.Raw.IsNull() {
		t.Errorf("a server deleted elsewhere should leave state: %v", gone.Diagnostics)
	}
}

// A server before 27.0 refuses the nts key, so it may only be sent when used.
func TestNTPServerResource_olderServer(t *testing.T) {
	ctx := context.Background()
	srv := newTimeServer("25.10.8")
	r := &NTPServerResource{client: newWSTestClient(ctx, t, srv.handle)}
	sch := schemaOf(t, ctx, r)
	raw := rawFromValues(t, ctx, sch, changed(ntpServerPlan, map[string]tftypes.Value{"id": str("4")}))
	state := tfsdk.State{Schema: sch.Schema, Raw: raw}

	created := &resource.CreateResponse{State: state}
	r.Create(ctx, resource.CreateRequest{Plan: tfsdk.Plan{Schema: sch.Schema, Raw: raw}}, created)
	updated := &resource.UpdateResponse{State: state}
	r.Update(ctx, resource.UpdateRequest{State: state, Plan: tfsdk.Plan{Schema: sch.Schema, Raw: raw}}, updated)
	if created.Diagnostics.HasError() || updated.Diagnostics.HasError() {
		t.Errorf("without nts: %v %v", created.Diagnostics, updated.Diagnostics)
	}

	withNTS := rawFromValues(t, ctx, sch, changed(ntpServerPlan, map[string]tftypes.Value{"nts": flag(true)}))
	refused := &resource.CreateResponse{State: state}
	r.Create(ctx, resource.CreateRequest{Plan: tfsdk.Plan{Schema: sch.Schema, Raw: withNTS}}, refused)
	if !refused.Diagnostics.HasError() || !strings.Contains(refused.Diagnostics[0].Detail(), "nts requires TrueNAS 27.0") {
		t.Errorf("nts on 25.10: %v", refused.Diagnostics)
	}
}

func TestNTPServerResource_errorsSurface(t *testing.T) {
	ctx := context.Background()
	srv := newTimeServer("27.0.0")
	srv.refuse = true
	r := &NTPServerResource{client: newWSTestClient(ctx, t, srv.handle)}
	sch := schemaOf(t, ctx, r)

	for what, raw := range map[string]tftypes.Value{
		"refused by the server": rawFromValues(t, ctx, sch, changed(ntpServerPlan, map[string]tftypes.Value{"id": str("4")})),
		"id that is no number":  rawFromValues(t, ctx, sch, changed(ntpServerPlan, map[string]tftypes.Value{"id": str("four")})),
		"undecodable":           tftypes.NewValue(tftypes.String, "not-an-object"),
	} {
		t.Run(what, func(t *testing.T) {
			state := tfsdk.State{Schema: sch.Schema, Raw: raw}
			plan := tfsdk.Plan{Schema: sch.Schema, Raw: raw}
			created := &resource.CreateResponse{State: state}
			r.Create(ctx, resource.CreateRequest{Plan: plan}, created)
			read := &resource.ReadResponse{State: state}
			r.Read(ctx, resource.ReadRequest{State: state}, read)
			updated := &resource.UpdateResponse{State: state}
			r.Update(ctx, resource.UpdateRequest{Plan: plan, State: state}, updated)
			deleted := &resource.DeleteResponse{State: state}
			r.Delete(ctx, resource.DeleteRequest{State: state}, deleted)
			for name, failed := range map[string]bool{
				"Create": created.Diagnostics.HasError(), "Read": read.Diagnostics.HasError(),
				"Update": updated.Diagnostics.HasError(), "Delete": deleted.Diagnostics.HasError(),
			} {
				if !failed {
					t.Errorf("%s reported success", name)
				}
			}
		})
	}
}

func TestNTPServerResource_importID(t *testing.T) {
	ctx := context.Background()
	r := &NTPServerResource{}
	sch := schemaOf(t, ctx, r)
	for id, ok := range map[string]bool{"4": true, "ntp.example.com": false} {
		resp := &resource.ImportStateResponse{State: tfsdk.State{Schema: sch.Schema, Raw: rawFromValues(t, ctx, sch, nil)}}
		r.ImportState(ctx, resource.ImportStateRequest{ID: id}, resp)
		if resp.Diagnostics.HasError() == ok {
			t.Errorf("import %q: %v", id, resp.Diagnostics)
		}
	}
}
