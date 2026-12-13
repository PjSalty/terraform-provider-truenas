package resources

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	truenas "github.com/PjSalty/terraform-provider-truenas/internal/types"
	"github.com/PjSalty/terraform-provider-truenas/internal/wsclient"
)

// scrubServer is a TrueNAS with the given scrub tasks. It records what is
// written, and answers a write with the task as it then is.
func scrubServer(t *testing.T, tasks ...truenas.ScrubTask) (*wsclient.Client, *[]string) {
	t.Helper()
	var writes []string
	ts := wsclient.NewTestServer(t, func(_ context.Context, method string, params []interface{}) (interface{}, *wsclient.RPCError) {
		id := 9
		switch method {
		case "pool.scrub.query":
			return tasks, nil
		case "pool.scrub.update":
			id = int(params[0].(float64))
		case "pool.scrub.create":
		default:
			return nil, &wsclient.RPCError{Code: wsclient.CodeMethodNotFound, Message: method}
		}
		data, err := json.Marshal(params[len(params)-1])
		if err != nil {
			t.Error(err)
		}
		writes = append(writes, method+" "+string(data))
		task := truenas.ScrubTask{ID: id, PoolName: "tank"}
		if err := json.Unmarshal(data, &task); err != nil {
			t.Error(err)
		}
		return task, nil
	})
	c, err := ts.NewClient(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return c, &writes
}

func scrubPlan(threshold int64, description string) map[string]tftypes.Value {
	return map[string]tftypes.Value{
		"pool": num(1), "threshold": num(threshold), "description": str(description), "enabled": flag(true),
		"schedule_minute": str("0"), "schedule_hour": str("3"), "schedule_dom": str("*"), "schedule_month": str("*"), "schedule_dow": str("7"),
	}
}

func TestScrubTaskResource_Create(t *testing.T) {
	const body = `{"description":"weekly","enabled":true,"pool":1,"schedule":{"dom":"*","dow":"7","hour":"3","minute":"0","month":"*"},"threshold":7}`
	automatic := truenas.ScrubTask{
		ID: 4, Pool: 1, PoolName: "tank", Threshold: 35, Enabled: true,
		Schedule: truenas.Schedule{Minute: "00", Hour: "00", Dom: "*", Month: "*", Dow: "7"},
	}
	changed := func(change func(*truenas.ScrubTask)) truenas.ScrubTask {
		task := automatic
		change(&task)
		return task
	}
	const refused = `the pool "tank" already has scrub task 4`
	for _, tc := range []struct {
		name    string
		tasks   []truenas.ScrubTask
		want    string
		wantID  string
		wantErr string
	}{
		{name: "the pool has none", want: "pool.scrub.create " + body, wantID: "9"},
		{
			name: "only another pool has one", tasks: []truenas.ScrubTask{changed(func(s *truenas.ScrubTask) { s.Pool = 2 })},
			want: "pool.scrub.create " + body, wantID: "9",
		},
		{name: "the one TrueNAS created", tasks: []truenas.ScrubTask{automatic}, want: "pool.scrub.update " + body, wantID: "4"},
		{name: "another threshold", tasks: []truenas.ScrubTask{changed(func(s *truenas.ScrubTask) { s.Threshold = 30 })}, wantErr: refused},
		{name: "a description", tasks: []truenas.ScrubTask{changed(func(s *truenas.ScrubTask) { s.Description = "x" })}, wantErr: refused},
		{name: "switched off", tasks: []truenas.ScrubTask{changed(func(s *truenas.ScrubTask) { s.Enabled = false })}, wantErr: refused},
		{name: "another time", tasks: []truenas.ScrubTask{changed(func(s *truenas.ScrubTask) { s.Schedule.Hour = "04" })}, wantErr: refused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			c, writes := scrubServer(t, tc.tasks...)
			r := &ScrubTaskResource{client: c}
			sch := schemaOf(t, ctx, r)
			resp := &resource.CreateResponse{State: primedStateV2(t, ctx, sch)}
			r.Create(ctx, resource.CreateRequest{Plan: planFromValues(t, ctx, sch, scrubPlan(7, "weekly"))}, resp)

			if tc.wantErr != "" {
				if len(*writes) != 0 {
					t.Errorf("wrote %v", *writes)
				}
				if errs := resp.Diagnostics.Errors(); len(errs) != 1 || !strings.Contains(errs[0].Detail(), tc.wantErr) {
					t.Errorf("diagnostics = %v, want %q", resp.Diagnostics, tc.wantErr)
				}
				return
			}
			if resp.Diagnostics.HasError() {
				t.Fatalf("Create: %v", resp.Diagnostics)
			}
			if got := strings.Join(*writes, "\n"); got != tc.want {
				t.Errorf("wrote %s\nwant  %s", got, tc.want)
			}
			var m ScrubTaskResourceModel
			if d := resp.State.Get(ctx, &m); d.HasError() {
				t.Fatal(d)
			}
			if m.ID.ValueString() != tc.wantID || m.PoolName.ValueString() != "tank" || m.Threshold.ValueInt64() != 7 {
				t.Errorf("state = %+v, want task %s", m, tc.wantID)
			}
		})
	}
}

// Both are values a user can go back to, and TrueNAS keeps the old one when
// they are not sent.
func TestScrubTaskResource_Update_sendsZeroAndEmpty(t *testing.T) {
	ctx := context.Background()
	c, writes := scrubServer(t)
	r := &ScrubTaskResource{client: c}
	sch := schemaOf(t, ctx, r)
	prior := scrubPlan(35, "weekly")
	prior["id"] = str("4")
	planned := scrubPlan(0, "")
	planned["id"] = str("4")
	resp := &resource.UpdateResponse{State: primedStateV2(t, ctx, sch)}
	r.Update(ctx, resource.UpdateRequest{Plan: planFromValues(t, ctx, sch, planned), State: stateFromValues(t, ctx, sch, prior)}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("Update: %v", resp.Diagnostics)
	}
	want := `pool.scrub.update {"description":"","enabled":true,"pool":1,"schedule":{"dom":"*","dow":"7","hour":"3","minute":"0","month":"*"},"threshold":0}`
	if got := strings.Join(*writes, "\n"); got != want {
		t.Errorf("wrote %s\nwant  %s", got, want)
	}
}
