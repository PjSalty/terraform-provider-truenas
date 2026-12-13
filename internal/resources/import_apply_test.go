package resources

// What the read after an import fills in, and what the first apply after it
// saves. The plans in between are in import_plan_test.go.

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	truenas "github.com/PjSalty/terraform-provider-truenas/internal/types"
	"github.com/PjSalty/terraform-provider-truenas/internal/wsclient"
)

// The server-side attributes of a pool are unknown in the plan of an update.
// Terraform refuses a result that still has an unknown value in it.
func TestPoolResource_Update_readsThePool(t *testing.T) {
	ctx := context.Background()
	answer := func(_ context.Context, method string, _ []interface{}) (interface{}, *wsclient.RPCError) {
		if method != "pool.get_instance" {
			t.Errorf("an update called %s, want only a read", method)
		}
		return map[string]interface{}{
			"id": 5, "name": "tank", "guid": "42", "path": "/mnt/tank", "status": "ONLINE", "healthy": true,
		}, nil
	}
	r := &PoolResource{client: newWSTestClient(ctx, t, answer)}
	sch := schemaOf(t, ctx, r)
	unknown := func(typ tftypes.Type) tftypes.Value { return tftypes.NewValue(typ, tftypes.UnknownValue) }
	plan := func(id string) map[string]tftypes.Value {
		return map[string]tftypes.Value{
			"id": str(id), "name": str("tank"), "checksum": str("SHA256"), "topology_json": str(`{"data":[]}`),
			"encryption": flag(false), "deduplication": str(""), "allow_duplicate_serials": flag(false),
			"guid": unknown(tftypes.String), "path": unknown(tftypes.String), "status": unknown(tftypes.String),
			"healthy": unknown(tftypes.Bool),
		}
	}
	state := stateFromValues(t, ctx, sch, map[string]tftypes.Value{"id": str("5"), "name": str("tank")})

	resp := &resource.UpdateResponse{State: state}
	r.Update(ctx, resource.UpdateRequest{Plan: planFromValues(t, ctx, sch, plan("5")), State: state}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("Update: %v", resp.Diagnostics)
	}
	var got PoolResourceModel
	if d := resp.State.Get(ctx, &got); d.HasError() {
		t.Fatalf("state get: %v", d)
	}
	if !resp.State.Raw.IsFullyKnown() {
		t.Errorf("state still has an unknown value: %s", resp.State.Raw)
	}
	if got.GUID.ValueString() != "42" || got.Checksum.ValueString() != "SHA256" || got.TopologyJSON.ValueString() != `{"data":[]}` {
		t.Errorf("state = %+v, want the pool as read and the planned arguments", got)
	}

	resp = &resource.UpdateResponse{State: state}
	r.Update(ctx, resource.UpdateRequest{Plan: planFromValues(t, ctx, sch, plan("tank")), State: state}, resp)
	if !resp.Diagnostics.HasError() {
		t.Error("an ID that is not a number was accepted")
	}
}

// privatekey is null in state after an import. The apply must save the
// configured key, or Terraform reports an inconsistent result.
func TestCertificateResource_Update_savesTheKeyAfterImport(t *testing.T) {
	ctx := context.Background()
	r := &CertificateResource{client: certificateFixtureClient(ctx, t)}
	sch := schemaOf(t, ctx, r)
	state := map[string]tftypes.Value{"id": str("9"), "name": str("tf-full"), "create_type": str("CERTIFICATE_CREATE_IMPORTED")}
	plan := map[string]tftypes.Value{"privatekey": str("configured")}
	for k, v := range state {
		plan[k] = v
	}

	resp := &resource.UpdateResponse{State: stateFromValues(t, ctx, sch, state)}
	r.Update(ctx, resource.UpdateRequest{
		Plan: planFromValues(t, ctx, sch, plan), State: stateFromValues(t, ctx, sch, state),
	}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("Update: %v", resp.Diagnostics)
	}
	var got CertificateResourceModel
	if d := resp.State.Get(ctx, &got); d.HasError() {
		t.Fatalf("state get: %v", d)
	}
	if got.Privatekey.ValueString() != "configured" {
		t.Errorf("privatekey = %s, want the configured key", got.Privatekey)
	}
}

func TestAppResource_Read_catalogSource(t *testing.T) {
	metadata := map[string]interface{}{"name": "plex", "train": "community"}
	for _, tc := range []struct {
		name                   string
		catalogApp, train      string
		metadata               interface{}
		wantCatalog, wantTrain string
	}{
		{"after an import", "", "stable", metadata, "plex", "community"},
		{"after an import, not reported", "", "stable", nil, "", "stable"},
		// The catalog can move an app to another train. A changed train
		// replaces the app, so the one in state stays.
		{"created, in another train by now", "plex", "stable", metadata, "plex", "stable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			body := appComposeBody(false)
			body["metadata"] = tc.metadata
			c, _ := newAppComposeTestClient(t, body, nil)
			r := &AppResource{client: c}
			state := stateFromValues(t, ctx, schemaOf(t, ctx, r), map[string]tftypes.Value{
				"id": str("sleeper"), "app_name": str("sleeper"), "catalog_app": str(tc.catalogApp), "train": str(tc.train),
			})
			resp := &resource.ReadResponse{State: state}
			r.Read(ctx, resource.ReadRequest{State: state}, resp)
			if resp.Diagnostics.HasError() {
				t.Fatalf("Read: %v", resp.Diagnostics)
			}
			var got AppResourceModel
			if d := resp.State.Get(ctx, &got); d.HasError() {
				t.Fatalf("state get: %v", d)
			}
			if got.CatalogApp.ValueString() != tc.wantCatalog || got.Train.ValueString() != tc.wantTrain {
				t.Errorf("catalog_app %s, train %s, want %q and %q", got.CatalogApp, got.Train, tc.wantCatalog, tc.wantTrain)
			}
		})
	}
}

// A new app without a train comes from stable, which is what TrueNAS does too.
func TestAppResource_Create_defaultTrain(t *testing.T) {
	ctx := context.Background()
	c, rec := newAppComposeTestClient(t, appComposeBody(false), nil)
	r := &AppResource{client: c}
	sch := schemaOf(t, ctx, r)
	resp := &resource.CreateResponse{State: primedStateV2(t, ctx, sch)}
	r.Create(ctx, resource.CreateRequest{Plan: planFromValues(t, ctx, sch, map[string]tftypes.Value{
		"app_name": str("sleeper"), "catalog_app": str("plex"), "version": str("latest"), "values": str("{}"),
		"train": tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
	})}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("Create: %v", resp.Diagnostics)
	}
	var got AppResourceModel
	if d := resp.State.Get(ctx, &got); d.HasError() {
		t.Fatalf("state get: %v", d)
	}
	if got.Train.ValueString() != "stable" || len(rec.create) != 1 || rec.create[0]["train"] != "stable" {
		t.Errorf("train %s in state, sent %v, want stable in both", got.Train, rec.create)
	}
}

func TestContainerResource_poolFromDataset(t *testing.T) {
	for _, tc := range []struct {
		name  string
		model types.String
		want  string
	}{
		{"after an import", types.StringNull(), "tank"},
		{"created without one", types.StringUnknown(), "tank"},
		{"created with an empty one", types.StringValue(""), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := ContainerResourceModel{Pool: tc.model}
			(&ContainerResource{}).mapResponseToModel(context.Background(),
				&truenas.Container{ID: 3, Name: "web", Dataset: "tank/.truenas_containers/containers/web"}, &m)
			if !m.Pool.Equal(types.StringValue(tc.want)) {
				t.Errorf("pool = %s, want %q", m.Pool, tc.want)
			}
		})
	}
}
