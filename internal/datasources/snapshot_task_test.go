package datasources

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tftypes"

	truenas "github.com/PjSalty/terraform-provider-truenas/internal/types"
	"github.com/PjSalty/terraform-provider-truenas/internal/wsclient"
)

func TestNewSnapshotTaskDataSource(t *testing.T) {
	if NewSnapshotTaskDataSource() == nil {
		t.Fatal("nil")
	}
}

func TestSnapshotTaskDataSource_Schema(t *testing.T) {
	ds := NewSnapshotTaskDataSource()
	resp := getDataSourceSchema(t.Context(), t, ds)
	for _, want := range []string{
		"id", "dataset", "recursive", "lifetime_value", "lifetime_unit",
		"naming_schema", "enabled", "allow_empty", "exclude",
		"schedule_minute", "schedule_hour", "schedule_dom", "schedule_month", "schedule_dow",
		"schedule_begin", "schedule_end",
	} {
		if _, ok := resp.Schema.GetAttributes()[want]; !ok {
			t.Errorf("missing attribute: %s", want)
		}
	}
}

func TestSnapshotTaskDataSource_Read_Success(t *testing.T) {
	c := newWSServer(t.Context(), t, wsReturn(truenas.SnapshotTask{
		ID:           11,
		Dataset:      "tank/data",
		Recursive:    true,
		Lifetime:     30,
		LifetimeUnit: "DAY",
		NamingSchema: "auto-%Y-%m-%d_%H-%M",
		Enabled:      true,
		AllowEmpty:   false,
		Exclude:      []string{"tank/data/scratch"},
		Schedule: truenas.TimeSchedule{
			Minute: "0", Hour: "2", Dom: "*", Month: "*", Dow: "*", Begin: "09:00", End: "17:00",
		},
	}))

	ds := NewSnapshotTaskDataSource().(*SnapshotTaskDataSource)
	ds.client = c
	cfg := buildConfig(t.Context(), t, ds, map[string]tftypes.Value{"id": int64Val(11)})
	resp := callRead(context.Background(), ds, cfg)
	if resp.Diagnostics.HasError() {
		t.Fatalf("Read: %v", resp.Diagnostics)
	}
	var state SnapshotTaskDataSourceModel
	_ = resp.State.Get(context.Background(), &state)
	if state.Dataset.ValueString() != "tank/data" {
		t.Errorf("Dataset: %q", state.Dataset.ValueString())
	}
	if !state.Recursive.ValueBool() {
		t.Errorf("Recursive false")
	}
	if state.LifetimeUnit.ValueString() != "DAY" {
		t.Errorf("LifetimeUnit: %q", state.LifetimeUnit.ValueString())
	}
	if state.Exclude.IsNull() {
		t.Fatal("Exclude null")
	}
	if state.ScheduleBegin.ValueString() != "09:00" || state.ScheduleEnd.ValueString() != "17:00" {
		t.Errorf("window from %s to %s", state.ScheduleBegin, state.ScheduleEnd)
	}
}

func TestSnapshotTaskDataSource_Read_Empty(t *testing.T) {
	c := newWSServer(t.Context(), t, wsReturn(truenas.SnapshotTask{ID: 1, Schedule: truenas.TimeSchedule{Minute: "*/15"}}))
	ds := NewSnapshotTaskDataSource().(*SnapshotTaskDataSource)
	ds.client = c
	cfg := buildConfig(t.Context(), t, ds, map[string]tftypes.Value{"id": int64Val(1)})
	resp := callRead(context.Background(), ds, cfg)
	if resp.Diagnostics.HasError() {
		t.Fatalf("Read: %v", resp.Diagnostics)
	}
}

func TestSnapshotTaskDataSource_Read_NotFound(t *testing.T) {
	c := newWSServer(t.Context(), t, wsError(wsclient.CodeMethodCallError, "[ENOENT] nope"))
	ds := NewSnapshotTaskDataSource().(*SnapshotTaskDataSource)
	ds.client = c
	cfg := buildConfig(t.Context(), t, ds, map[string]tftypes.Value{"id": int64Val(99)})
	resp := callRead(context.Background(), ds, cfg)
	if !resp.Diagnostics.HasError() {
		t.Fatal("expected error")
	}
}
