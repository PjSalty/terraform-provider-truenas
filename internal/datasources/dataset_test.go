package datasources

import (
	"context"
	"testing"

	"github.com/PjSalty/terraform-provider-truenas/internal/wsclient"

	"github.com/hashicorp/terraform-plugin-go/tftypes"

	truenas "github.com/PjSalty/terraform-provider-truenas/internal/types"
)

func TestDatasetDataSource_Schema(t *testing.T) {
	ds := NewDatasetDataSource()
	resp := getDataSourceSchema(t.Context(), t, ds)
	attrs := resp.Schema.GetAttributes()
	for _, want := range []string{
		"id", "name", "pool", "type", "mount_point", "compression",
		"atime", "deduplication", "quota", "refquota", "comments",
		"sync", "readonly", "record_size",
	} {
		if _, ok := attrs[want]; !ok {
			t.Errorf("missing attribute: %s", want)
		}
	}
}

func TestDatasetDataSource_Read_Success(t *testing.T) {
	c := newWSServer(t.Context(), t, wsReturn(truenas.DatasetResponse{
		ID:         "tank/data",
		Name:       "data",
		Pool:       "tank",
		Type:       "FILESYSTEM",
		MountPoint: "/mnt/tank/data",
		Compression: &truenas.PropertyValue{
			Value: "lz4",
		},
		Atime: &truenas.PropertyValue{Value: "on"},
		Quota: &truenas.PropertyRawVal{
			Value:    "10G",
			Rawvalue: "10737418240",
		},
		Refquota: &truenas.PropertyRawVal{
			Value:    "5G",
			Rawvalue: "5368709120",
		},
		Sync:          &truenas.PropertyValue{Value: "standard"},
		Readonly:      &truenas.PropertyValue{Value: "off"},
		RecordSize:    &truenas.PropertyValue{Value: "128K"},
		Deduplication: &truenas.PropertyValue{Value: "off"},
		Comments:      &truenas.PropertyValue{Value: "hello"},
	}))

	ds := NewDatasetDataSource().(*DatasetDataSource)
	ds.client = c

	cfg := buildConfig(t.Context(), t, ds, map[string]tftypes.Value{
		"id": strVal("tank/data"),
	})
	resp := callRead(context.Background(), ds, cfg)
	if resp.Diagnostics.HasError() {
		t.Fatalf("Read: %v", resp.Diagnostics)
	}

	var state DatasetDataSourceModel
	_ = resp.State.Get(context.Background(), &state)
	if state.Name.ValueString() != "data" {
		t.Errorf("Name: got %q", state.Name.ValueString())
	}
	if state.Pool.ValueString() != "tank" {
		t.Errorf("Pool: got %q", state.Pool.ValueString())
	}
	if state.MountPoint.ValueString() != "/mnt/tank/data" {
		t.Errorf("MountPoint: got %q", state.MountPoint.ValueString())
	}
	if state.Compression.ValueString() != "lz4" {
		t.Errorf("Compression: got %q", state.Compression.ValueString())
	}
	if state.Quota.ValueInt64() != 10737418240 {
		t.Errorf("Quota: got %d", state.Quota.ValueInt64())
	}
	if state.Refquota.ValueInt64() != 5368709120 {
		t.Errorf("Refquota: got %d", state.Refquota.ValueInt64())
	}
}

// TrueNAS 25.10 and newer keep the comment with the user properties and leave
// the top-level field null or out of the reply.
func TestDatasetDataSource_Read_CommentInUserProperties(t *testing.T) {
	c := newWSServer(t.Context(), t, wsReturn(truenas.DatasetResponse{
		ID: "tank/a", Name: "a", Pool: "tank", Type: "FILESYSTEM",
		UserProperties: map[string]*truenas.PropertyValue{"comments": {Value: "kept"}},
	}))
	ds := NewDatasetDataSource().(*DatasetDataSource)
	ds.client = c

	resp := callRead(context.Background(), ds, buildConfig(t.Context(), t, ds, map[string]tftypes.Value{"id": strVal("tank/a")}))
	if resp.Diagnostics.HasError() {
		t.Fatalf("Read: %v", resp.Diagnostics)
	}
	var got DatasetDataSourceModel
	resp.State.Get(context.Background(), &got)
	if got.Comments.ValueString() != "kept" {
		t.Errorf("comments = %v, want kept", got.Comments)
	}
}

func TestDatasetDataSource_Read_MinimalFields(t *testing.T) {
	// Only required fields populated, none of the property pointers set.
	c := newWSServer(t.Context(), t, wsReturn(truenas.DatasetResponse{
		ID:   "tank/minimal",
		Name: "minimal",
		Pool: "tank",
		Type: "FILESYSTEM",
	}))

	ds := NewDatasetDataSource().(*DatasetDataSource)
	ds.client = c

	cfg := buildConfig(t.Context(), t, ds, map[string]tftypes.Value{
		"id": strVal("tank/minimal"),
	})
	resp := callRead(context.Background(), ds, cfg)
	if resp.Diagnostics.HasError() {
		t.Fatalf("Read: %v", resp.Diagnostics)
	}
}

func TestDatasetDataSource_Read_NotFound(t *testing.T) {
	c := newWSServer(t.Context(), t, wsError(wsclient.CodeMethodCallError, "[ENOENT] not found"))

	ds := NewDatasetDataSource().(*DatasetDataSource)
	ds.client = c

	cfg := buildConfig(t.Context(), t, ds, map[string]tftypes.Value{
		"id": strVal("tank/missing"),
	})
	resp := callRead(context.Background(), ds, cfg)
	if !resp.Diagnostics.HasError() {
		t.Fatal("expected error")
	}
}

func TestDatasetDataSource_Read_ServerError(t *testing.T) {
	c := newWSServer(t.Context(), t, wsError(wsclient.CodeMethodCallError, "simulated server error"))

	ds := NewDatasetDataSource().(*DatasetDataSource)
	ds.client = c

	cfg := buildConfig(t.Context(), t, ds, map[string]tftypes.Value{
		"id": strVal("tank/x"),
	})
	resp := callRead(context.Background(), ds, cfg)
	if !resp.Diagnostics.HasError() {
		t.Fatal("expected error")
	}
}
