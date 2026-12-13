package resources

import (
	"context"
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	truenas "github.com/PjSalty/terraform-provider-truenas/internal/types"
	"github.com/PjSalty/terraform-provider-truenas/internal/wsclient"
)

// s3Server stands in for the S3 service of TrueNAS 27.0. It keeps one record
// per namespace, applies a create or update to it the way TrueNAS does, and
// remembers the last request body.
type s3Server struct {
	records map[string]map[string]interface{}
	body    map[string]interface{}
	calls   []string
}

func newS3Server() *s3Server {
	return &s3Server{records: map[string]map[string]interface{}{
		"s3": {
			"id": 1, "listeners": []interface{}{}, "servers": 1, "certificate": nil, "region": "",
			"log_level": "NOTICE", "default_audit": []interface{}{}, "default_audit_overflow": "DROP",
			"global_grants": []interface{}{}, "managed_root_dataset": "",
		},
		"s3.accesskey": {
			"id": 4, "access_key": "GENERATEDKEY0000", "secret": "generated-secret", "enabled": true,
			"expires_at": nil, "manage_buckets": false, "status": "ENABLED",
		},
		"sharing.s3": {
			"id": 7, "dataset": "tank/s3/photos", "layout": "BUCKET", "enabled": true, "grants": []interface{}{},
			"permissions_model": "S3", "object_ownership": "BUCKET_OWNER_ENFORCED", "versioning": "OFF",
			"snapshot_versions": []interface{}{}, "snapshot_versions_max": 64, "multipart_etag": "MINTED",
			"object_lock": false, "object_lock_default_mode": nil, "object_lock_default_days": nil,
			"audit": nil, "audit_overflow": nil,
		},
	}}
}

func (s *s3Server) handle(_ context.Context, method string, params []interface{}) (interface{}, *wsclient.RPCError) {
	s.calls = append(s.calls, method)
	dot := strings.LastIndex(method, ".")
	ns, verb := method[:dot], method[dot+1:]
	record := s.records[ns]
	if record == nil {
		return nil, &wsclient.RPCError{Code: wsclient.CodeMethodCallError, Message: "[ENOENT] None: " + ns + " does not exist"}
	}
	answer := maps.Clone(record)
	switch verb {
	case "create", "update":
		s.body, _ = params[len(params)-1].(map[string]interface{})
		maps.Copy(record, s.body)
		if record["permissions_model"] == "MULTIPROTOCOL" {
			record["object_ownership"] = "OBJECT_WRITER"
		}
		answer = maps.Clone(record)
		if verb == "update" {
			delete(answer, "secret")
		}
	case "delete":
		delete(s.records, ns)
		return true, nil
	default:
		delete(answer, "secret")
	}
	return answer, nil
}

// s3Client returns a client for a fresh stand-in server.
func s3Client(ctx context.Context, t *testing.T) (*wsclient.Client, *s3Server) {
	t.Helper()
	srv := newS3Server()
	return newWSTestClient(ctx, t, srv.handle), srv
}

func strSet(vals ...string) tftypes.Value {
	items := make([]tftypes.Value, len(vals))
	for i, v := range vals {
		items[i] = str(v)
	}
	return tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, items)
}

// grantSet builds a set of grants from principal type, id (-1 for none) and access.
func grantSet(ctx context.Context, grants ...[3]interface{}) tftypes.Value {
	typ := s3GrantType.TerraformType(ctx)
	items := make([]tftypes.Value, 0, len(grants))
	for _, g := range grants {
		principal, _ := g[0].(string)
		xid, _ := g[1].(int)
		access, _ := g[2].(string)
		id := tftypes.NewValue(tftypes.Number, nil)
		if xid >= 0 {
			id = num(int64(xid))
		}
		items = append(items, tftypes.NewValue(typ, map[string]tftypes.Value{
			"principal_type": str(principal), "xid": id, "access": str(access),
		}))
	}
	return tftypes.NewValue(tftypes.Set{ElementType: typ}, items)
}

func listenerList(ctx context.Context, address string, port int64, tls bool) tftypes.Value {
	typ := s3ListenerType.TerraformType(ctx)
	return tftypes.NewValue(tftypes.List{ElementType: typ}, []tftypes.Value{
		tftypes.NewValue(typ, map[string]tftypes.Value{"address": str(address), "port": num(port), "tls": flag(tls)}),
	})
}

// s3Case is one of the three resources with a plan that sets its arguments.
type s3Case struct {
	new    func(*wsclient.Client) resource.Resource
	id     string
	vals   map[string]tftypes.Value
	create string // the request body a create has to send
	// nullInSet breaks the conversion of one collection: TrueNAS takes no
	// null in a list, so a plan that has one has to fail.
	nullInSet string
}

func s3Cases(ctx context.Context) map[string]s3Case {
	return map[string]s3Case{
		"config": {
			new: func(c *wsclient.Client) resource.Resource { return &S3ConfigResource{client: c} },
			id:  s3ConfigSingletonID,
			vals: map[string]tftypes.Value{
				"listeners": listenerList(ctx, "0.0.0.0", 9100, true), "servers": num(2), "certificate": num(3),
				"region": str("home"), "log_level": str("INFO"), "default_audit": strSet("PutObject", "GetObject"),
				"default_audit_overflow": str("DROP"), "managed_root_dataset": str("tank/s3"),
				"global_grants": grantSet(ctx, [3]interface{}{"EVERYONE", -1, "READONLY"}),
			},
			create: `{"listeners":[{"address":"0.0.0.0","port":9100,"tls":true}],"servers":2,"certificate":3,` +
				`"region":"home","log_level":"INFO","default_audit":["GetObject","PutObject"],` +
				`"default_audit_overflow":"DROP","managed_root_dataset":"tank/s3",` +
				`"global_grants":[{"principal_type":"EVERYONE","xid":null,"access":"READONLY"}]}`,
			nullInSet: "default_audit",
		},
		"access key": {
			new: func(c *wsclient.Client) resource.Resource { return &S3AccessKeyResource{client: c} },
			id:  "4",
			vals: map[string]tftypes.Value{
				"name": str("backup"), "username": str("svc"), "enabled": flag(true), "manage_buckets": flag(true),
				"access_key": str("AKIAEXAMPLE00000"), "secret": str("a-chosen-secret-value"),
				"expires_at": str("2030-01-31T00:00:00-06:00"),
			},
			create: `{"name":"backup","username":"svc","access_key":"AKIAEXAMPLE00000","secret":"a-chosen-secret-value",` +
				`"enabled":true,"expires_at":{"$date":1896069600000},"manage_buckets":true}`,
		},
		"bucket": {
			new: func(c *wsclient.Client) resource.Resource { return &S3BucketResource{client: c} },
			id:  "7",
			vals: map[string]tftypes.Value{
				"name": str("photos"), "dataset": str("tank/photos"), "layout": str("BUCKET"), "enabled": flag(true),
				"owner": str("svc"), "permissions_model": str("S3"), "object_ownership": str("BUCKET_OWNER_PREFERRED"),
				"versioning": str("ENABLED"), "snapshot_versions": strSet("auto-*"), "snapshot_versions_max": num(10),
				"multipart_etag": str("COMPOSITE"), "object_lock": flag(true),
				"object_lock_default_mode": str("GOVERNANCE"), "object_lock_default_days": num(30),
				"audit": strSet("ALL"), "audit_overflow": str("BACKPRESSURE"),
				"grants": grantSet(ctx, [3]interface{}{"USER", 3000, "READWRITE"}),
			},
			create: `{"name":"photos","dataset":"tank/photos","layout":"BUCKET","enabled":true,"owner":"svc",` +
				`"grants":[{"principal_type":"USER","xid":3000,"access":"READWRITE"}],"permissions_model":"S3",` +
				`"object_ownership":"BUCKET_OWNER_PREFERRED","versioning":"ENABLED","snapshot_versions":["auto-*"],` +
				`"snapshot_versions_max":10,"multipart_etag":"COMPOSITE","object_lock":true,` +
				`"object_lock_default_mode":"GOVERNANCE","object_lock_default_days":30,"audit":"ALL",` +
				`"audit_overflow":"BACKPRESSURE"}`,
			nullInSet: "audit",
		},
	}
}

// A create sends every argument, and create, read and update leave exactly
// the planned values in state.
func TestS3Resources_lifecycle(t *testing.T) {
	ctx := context.Background()
	for name, tc := range s3Cases(ctx) {
		t.Run(name, func(t *testing.T) {
			c, srv := s3Client(ctx, t)
			r := tc.new(c)
			sch := schemaOf(t, ctx, r)
			plan := planFromValues(t, ctx, sch, tc.vals)

			check := func(what string, st tfsdk.State) {
				t.Helper()
				var got map[string]tftypes.Value
				if err := st.Raw.As(&got); err != nil {
					t.Fatal(err)
				}
				for attribute, want := range tc.vals {
					if !got[attribute].Equal(want) {
						t.Errorf("after %s, %s = %s, want %s", what, attribute, got[attribute], want)
					}
				}
				if !got["id"].Equal(str(tc.id)) {
					t.Errorf("after %s, id = %s, want %s", what, got["id"], tc.id)
				}
			}

			created := &resource.CreateResponse{State: primedStateV2(t, ctx, sch)}
			r.Create(ctx, resource.CreateRequest{Plan: plan}, created)
			if created.Diagnostics.HasError() {
				t.Fatalf("Create: %v", created.Diagnostics)
			}
			var want map[string]interface{}
			if err := json.Unmarshal([]byte(tc.create), &want); err != nil {
				t.Fatal(err)
			}
			if got, want := jsonOf(t, srv.body), jsonOf(t, want); got != want {
				t.Errorf("create sent\n%s\nwant\n%s", got, want)
			}
			check("create", created.State)

			read := &resource.ReadResponse{State: created.State}
			r.Read(ctx, resource.ReadRequest{State: created.State}, read)
			if read.Diagnostics.HasError() {
				t.Fatalf("Read: %v", read.Diagnostics)
			}
			check("read", read.State)

			updated := &resource.UpdateResponse{State: read.State}
			r.Update(ctx, resource.UpdateRequest{Plan: plan, State: read.State}, updated)
			if updated.Diagnostics.HasError() {
				t.Fatalf("Update: %v", updated.Diagnostics)
			}
			check("update", updated.State)
			for _, fixed := range []string{"dataset", "layout", "username", "access_key", "secret"} {
				if _, sent := srv.body[fixed]; sent {
					t.Errorf("update sent %s, which TrueNAS does not take on an update", fixed)
				}
			}

			deleted := &resource.DeleteResponse{State: updated.State}
			srv.calls = nil
			r.Delete(ctx, resource.DeleteRequest{State: updated.State}, deleted)
			if deleted.Diagnostics.HasError() {
				t.Fatalf("Delete: %v", deleted.Diagnostics)
			}
			if tc.id == s3ConfigSingletonID {
				if len(srv.calls) != 0 {
					t.Errorf("deleting the configuration called %v, want no call", srv.calls)
				}
				return
			}

			// The record is gone now: a second delete is fine, a read drops it.
			r.Delete(ctx, resource.DeleteRequest{State: updated.State}, deleted)
			if deleted.Diagnostics.HasError() {
				t.Errorf("deleting an absent record: %v", deleted.Diagnostics)
			}
			gone := &resource.ReadResponse{State: updated.State}
			r.Read(ctx, resource.ReadRequest{State: updated.State}, gone)
			if gone.Diagnostics.HasError() || !gone.State.Raw.IsNull() {
				t.Errorf("reading an absent record kept it in state (%v)", gone.Diagnostics)
			}
		})
	}
}

func jsonOf(t *testing.T, v interface{}) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// What a configuration leaves out is left out of the request, so that
// TrueNAS applies its default or keeps its value. The fields for which null
// is a value are sent as null.
func TestS3Resources_unsetIsNotSent(t *testing.T) {
	ctx := context.Background()
	unknownString := tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
	for name, tc := range map[string]struct {
		vals map[string]tftypes.Value
		want string
	}{
		"config": {nil, `{}`},
		"access key": {
			map[string]tftypes.Value{
				"name": str("backup"), "username": str("svc"), "enabled": flag(true), "manage_buckets": flag(false),
				"access_key": unknownString, "secret": unknownString, "status": unknownString,
			},
			`{"enabled":true,"expires_at":null,"manage_buckets":false,"name":"backup","username":"svc"}`,
		},
		"bucket": {
			map[string]tftypes.Value{
				"name": str("photos"), "owner": str("svc"), "layout": str("BUCKET"), "enabled": flag(true),
				"grants": grantSet(ctx), "dataset": unknownString, "permissions_model": unknownString,
				"object_ownership": unknownString, "versioning": unknownString, "multipart_etag": unknownString,
			},
			`{"audit":null,"audit_overflow":null,"enabled":true,"grants":[],"layout":"BUCKET","name":"photos",` +
				`"object_lock_default_days":null,"object_lock_default_mode":null,"owner":"svc"}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			c, srv := s3Client(ctx, t)
			r := s3Cases(ctx)[name].new(c)
			sch := schemaOf(t, ctx, r)
			resp := &resource.CreateResponse{State: primedStateV2(t, ctx, sch)}
			r.Create(ctx, resource.CreateRequest{Plan: planFromValues(t, ctx, sch, tc.vals)}, resp)
			if resp.Diagnostics.HasError() {
				t.Fatalf("Create: %v", resp.Diagnostics)
			}
			if got := jsonOf(t, srv.body); got != tc.want {
				t.Errorf("create sent\n%s\nwant\n%s", got, tc.want)
			}
			if !resp.State.Raw.IsFullyKnown() {
				t.Errorf("state still has an unknown value: %s", resp.State.Raw)
			}

			// Terraform refuses a null in the plan that comes back as a value.
			var state map[string]tftypes.Value
			if err := resp.State.Raw.As(&state); err != nil {
				t.Fatal(err)
			}
			for _, attribute := range []string{
				"expires_at", "audit", "audit_overflow", "object_lock_default_mode", "object_lock_default_days",
			} {
				if v, ok := state[attribute]; ok && !v.IsNull() {
					t.Errorf("%s was left out and reads back as %s", attribute, v)
				}
			}
		})
	}
}

// The secret comes back from a create and from nothing else.
func TestS3AccessKeyResource_keepsGeneratedSecret(t *testing.T) {
	ctx := context.Background()
	c, _ := s3Client(ctx, t)
	r := &S3AccessKeyResource{client: c}
	sch := schemaOf(t, ctx, r)
	vals := map[string]tftypes.Value{"name": str("backup"), "username": str("svc"), "enabled": flag(true), "manage_buckets": flag(false)}
	plan := planFromValues(t, ctx, sch, vals)

	secret := func(st tfsdk.State) string {
		t.Helper()
		var v types.String
		if diags := st.GetAttribute(ctx, path.Root("secret"), &v); diags.HasError() {
			t.Fatal(diags)
		}
		return v.ValueString()
	}

	created := &resource.CreateResponse{State: primedStateV2(t, ctx, sch)}
	r.Create(ctx, resource.CreateRequest{Plan: plan}, created)
	if created.Diagnostics.HasError() || secret(created.State) != "generated-secret" {
		t.Fatalf("after create, secret = %q (%v)", secret(created.State), created.Diagnostics)
	}
	read := &resource.ReadResponse{State: created.State}
	r.Read(ctx, resource.ReadRequest{State: created.State}, read)
	if secret(read.State) != "generated-secret" {
		t.Errorf("after read, secret = %q", secret(read.State))
	}
	updated := &resource.UpdateResponse{State: read.State}
	r.Update(ctx, resource.UpdateRequest{Plan: plan, State: read.State}, updated)
	if updated.Diagnostics.HasError() || secret(updated.State) != "generated-secret" {
		t.Errorf("after update, secret = %q (%v)", secret(updated.State), updated.Diagnostics)
	}
}

// A key whose account is gone has no username. The state keeps the one it
// had, so the next plan does not replace the key over it.
func TestS3AccessKeyResource_missingAccountKeepsUsername(t *testing.T) {
	model := &S3AccessKeyResourceModel{Username: types.StringValue("svc")}
	(&S3AccessKeyResource{}).mapResponseToModel(&truenas.S3AccessKey{ID: 4, Status: "USER_MISSING"}, model)
	if model.Username.ValueString() != "svc" || model.Status.ValueString() != "USER_MISSING" {
		t.Errorf("username = %v, status = %v", model.Username, model.Status)
	}
}

func TestKeepSameTime(t *testing.T) {
	at, err := s3KeyExpiry(types.StringValue("2030-01-31T06:00:00Z"))
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		current types.String
		server  *truenas.Timestamp
		want    types.String
	}{
		"another offset":    {types.StringValue("2030-01-31T00:00:00-06:00"), at, types.StringValue("2030-01-31T00:00:00-06:00")},
		"changed elsewhere": {types.StringValue("2031-01-31T00:00:00Z"), at, types.StringValue("2030-01-31T06:00:00Z")},
		"imported":          {types.StringNull(), at, types.StringValue("2030-01-31T06:00:00Z")},
		"removed elsewhere": {types.StringValue("2030-01-31T06:00:00Z"), nil, types.StringNull()},
	} {
		t.Run(name, func(t *testing.T) {
			if got := keepSameTime(tc.current, tc.server); !got.Equal(tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestKeepSameName(t *testing.T) {
	if got := keepSameName(types.StringValue(`CORP\Svc`), `corp\svc`); got.ValueString() != `CORP\Svc` {
		t.Errorf("another case replaced the configured name with %v", got)
	}
	if got := keepSameName(types.StringValue("old"), "new"); got.ValueString() != "new" {
		t.Errorf("a different name reads as %v", got)
	}
}

// Every failure has to reach the user as a diagnostic.
func TestS3Resources_errorsSurface(t *testing.T) {
	ctx := context.Background()
	failing := newWSTestClient(ctx, t, func(_ context.Context, _ string, _ []interface{}) (interface{}, *wsclient.RPCError) {
		return nil, &wsclient.RPCError{Code: wsclient.CodeMethodCallError, Message: "[EINVAL] nope"}
	})

	for name, tc := range s3Cases(ctx) {
		r := tc.new(failing)
		sch := schemaOf(t, ctx, r)
		bogus := tftypes.NewValue(tftypes.String, "not-an-object")
		with := func(attribute string, v tftypes.Value) map[string]tftypes.Value {
			vals := maps.Clone(tc.vals)
			vals["id"] = str(tc.id)
			vals[attribute] = v
			return vals
		}

		inputs := map[string]tftypes.Value{
			"refused by the server": rawFromValues(t, ctx, sch, with("id", str(tc.id))),
			"undecodable":           bogus,
		}
		if tc.id != s3ConfigSingletonID {
			inputs["id that is no number"] = rawFromValues(t, ctx, sch, with("id", str("seven")))
		}
		if tc.nullInSet != "" {
			inputs["null in "+tc.nullInSet] = rawFromValues(t, ctx, sch, with(tc.nullInSet,
				tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, []tftypes.Value{tftypes.NewValue(tftypes.String, nil)})))
		}
		if name == "access key" {
			inputs["expiry that is no time"] = rawFromValues(t, ctx, sch, with("expires_at", str("tomorrow")))
		}

		for what, raw := range inputs {
			t.Run(name+"/"+what, func(t *testing.T) {
				st := tfsdk.State{Schema: sch.Schema, Raw: raw}
				plan := tfsdk.Plan{Schema: sch.Schema, Raw: raw}

				created := &resource.CreateResponse{State: st}
				r.Create(ctx, resource.CreateRequest{Plan: plan}, created)
				updated := &resource.UpdateResponse{State: st}
				r.Update(ctx, resource.UpdateRequest{Plan: plan, State: st}, updated)
				read := &resource.ReadResponse{State: st}
				r.Read(ctx, resource.ReadRequest{State: st}, read)
				deleted := &resource.DeleteResponse{State: st}
				r.Delete(ctx, resource.DeleteRequest{State: st}, deleted)

				if !created.Diagnostics.HasError() {
					t.Error("Create reported success")
				}
				if !updated.Diagnostics.HasError() {
					t.Error("Update reported success")
				}
				if !read.Diagnostics.HasError() {
					t.Error("Read reported success")
				}
				if tc.id != s3ConfigSingletonID && !deleted.Diagnostics.HasError() {
					t.Error("Delete reported success")
				}
			})
		}
	}
}

func TestS3Resources_importID(t *testing.T) {
	ctx := context.Background()
	for name, tc := range s3Cases(ctx) {
		t.Run(name, func(t *testing.T) {
			r, ok := tc.new(nil).(resource.ResourceWithImportState)
			if !ok {
				t.Fatal("the resource cannot be imported")
			}
			sch := schemaOf(t, ctx, r)
			for id, wantErr := range map[string]bool{tc.id: false, "photos": true} {
				resp := &resource.ImportStateResponse{State: primedStateV2(t, ctx, sch)}
				r.ImportState(ctx, resource.ImportStateRequest{ID: id}, resp)
				if resp.Diagnostics.HasError() != wantErr {
					t.Errorf("importing %q: %v, want an error: %v", id, resp.Diagnostics, wantErr)
				}
			}
		})
	}
}

// A configuration or plan that does not decode has to stop the hooks that run
// before an apply.
func TestS3BucketResource_undecodablePlanStops(t *testing.T) {
	ctx := context.Background()
	r := &S3BucketResource{}
	sch := schemaOf(t, ctx, r)
	bogus := tftypes.NewValue(tftypes.String, "not-an-object")
	cfg := tfsdk.Config{Schema: sch.Schema, Raw: bogus}

	validated := &resource.ValidateConfigResponse{}
	r.ValidateConfig(ctx, resource.ValidateConfigRequest{Config: cfg}, validated)
	if !validated.Diagnostics.HasError() {
		t.Error("ValidateConfig accepted a configuration it could not decode")
	}
	planned := &resource.ModifyPlanResponse{}
	r.ModifyPlan(ctx, resource.ModifyPlanRequest{
		Config: cfg,
		Plan:   tfsdk.Plan{Schema: sch.Schema, Raw: bogus},
		State:  tfsdk.State{Schema: sch.Schema, Raw: bogus},
	}, planned)
	if !planned.Diagnostics.HasError() {
		t.Error("ModifyPlan accepted a plan it could not decode")
	}
}
