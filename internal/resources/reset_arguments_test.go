package resources

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/PjSalty/terraform-provider-truenas/internal/wsclient"
)

// sentOnUpdate runs an update from the arguments in state to those in plan and
// returns the request. The server answers with answer.
func sentOnUpdate(t *testing.T, method string, answer map[string]interface{}, newResource func(*wsclient.Client) resource.Resource, state, plan map[string]tftypes.Value) (map[string]interface{}, *resource.UpdateResponse) {
	t.Helper()
	ctx := context.Background()
	var sent map[string]interface{}
	ts := wsclient.NewTestServer(t, func(_ context.Context, got string, params []interface{}) (interface{}, *wsclient.RPCError) {
		if got == method {
			b, err := json.Marshal(params[1])
			if err != nil {
				t.Error(err)
			}
			if err := json.Unmarshal(b, &sent); err != nil {
				t.Error(err)
			}
		}
		if got == "core.get_jobs" {
			return []interface{}{map[string]interface{}{"id": 1, "state": "SUCCESS", "result": answer}}, nil
		}
		if got == "tunable.update" { // the only one that runs as a job
			return 1, nil
		}
		return answer, nil
	})
	c, err := ts.NewClient(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r := newResource(c)
	sch := schemaOf(t, ctx, r)
	resp := &resource.UpdateResponse{State: primedStateV2(t, ctx, sch)}
	r.Update(ctx, resource.UpdateRequest{Plan: planFromValues(t, ctx, sch, plan), State: stateFromValues(t, ctx, sch, state)}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	return sent, resp
}

// An argument taken out of the configuration goes back to what TrueNAS does
// without it. Left out of the request, TrueNAS would keep the old value and
// Terraform would fail the apply: the plan said null.
func TestUpdate_resetsRemovedArguments(t *testing.T) {
	for _, tc := range []struct {
		method  string
		new     func(*wsclient.Client) resource.Resource
		always  map[string]tftypes.Value
		removed map[string]tftypes.Value
		answer  map[string]interface{}
		want    interface{}
	}{
		{
			method:  "nvmet.subsys.update",
			new:     func(c *wsclient.Client) resource.Resource { return &NVMetSubsysResource{client: c} },
			always:  map[string]tftypes.Value{"id": str("1"), "name": str("a")},
			removed: map[string]tftypes.Value{"pi_enable": flag(true), "qid_max": num(16), "ieee_oui": str("001122"), "ana": flag(true)},
			answer:  map[string]interface{}{"id": 1, "name": "a"},
		},
		{
			method:  "nvmet.port.update",
			new:     func(c *wsclient.Client) resource.Resource { return &NVMetPortResource{client: c} },
			always:  map[string]tftypes.Value{"id": str("1"), "addr_trtype": str("TCP"), "addr_traddr": str("127.0.0.1")},
			removed: map[string]tftypes.Value{"inline_data_size": num(8192), "max_queue_size": num(64), "pi_enable": flag(true)},
			answer:  map[string]interface{}{"id": 1, "addr_trtype": "TCP", "addr_traddr": "127.0.0.1", "addr_trsvcid": 4420},
		},
		{
			method:  "nvmet.host.update",
			new:     func(c *wsclient.Client) resource.Resource { return &NVMetHostResource{client: c} },
			always:  map[string]tftypes.Value{"id": str("1"), "hostnqn": str("nqn.2014-08.org.nvmexpress:a"), "dhchap_hash": str("SHA-256")},
			removed: map[string]tftypes.Value{"dhchap_key": str("k"), "dhchap_ctrl_key": str("c"), "dhchap_dhgroup": str("2048-BIT")},
			answer:  map[string]interface{}{"id": 1, "hostnqn": "nqn.2014-08.org.nvmexpress:a", "dhchap_hash": "SHA-256"},
		},
		{
			method:  "kerberos.realm.update",
			new:     func(c *wsclient.Client) resource.Resource { return &KerberosRealmResource{client: c} },
			always:  map[string]tftypes.Value{"id": str("1"), "realm": str("EXAMPLE.COM")},
			removed: map[string]tftypes.Value{"primary_kdc": str("kdc.example.com")},
			answer:  map[string]interface{}{"id": 1, "realm": "EXAMPLE.COM", "kdc": []string{}, "admin_server": []string{}, "kpasswd_server": []string{}},
		},
		{
			method: "cloud_backup.update",
			new:    func(c *wsclient.Client) resource.Resource { return &CloudBackupResource{client: c} },
			always: map[string]tftypes.Value{
				"id": str("1"), "path": str("/mnt/tank/a"), "credentials": num(1), "password": str("p"), "keep_last": num(1),
				"attributes_json": str(`{"bucket":"b","folder":""}`),
			},
			removed: map[string]tftypes.Value{"include": strList("*.a"), "exclude": strList("*.b")},
			answer: map[string]interface{}{
				"id": 1, "path": "/mnt/tank/a", "credentials": map[string]interface{}{"id": 1}, "keep_last": 1,
				"attributes": map[string]interface{}{"bucket": "b", "folder": ""}, "include": []string{}, "exclude": []string{},
			},
			want: []interface{}{},
		},
	} {
		t.Run(tc.method, func(t *testing.T) {
			state := map[string]tftypes.Value{}
			for _, m := range []map[string]tftypes.Value{tc.always, tc.removed} {
				for k, v := range m {
					state[k] = v
				}
			}
			sent, resp := sentOnUpdate(t, tc.method, tc.answer, tc.new, state, tc.always)
			var after map[string]tftypes.Value
			if err := resp.State.Raw.As(&after); err != nil {
				t.Fatal(err)
			}
			for name := range tc.removed {
				got, ok := sent[name]
				gotJSON, _ := json.Marshal(got)
				wantJSON, _ := json.Marshal(tc.want)
				if !ok || string(gotJSON) != string(wantJSON) {
					t.Errorf("%s: sent %s (in the request: %t), want %s", name, gotJSON, ok, wantJSON)
				}
				if !after[name].IsNull() {
					t.Errorf("%s: state has %s, the plan said null", name, after[name])
				}
			}
		})
	}
}

// An argument set to "" or 0 is emptied on the server. Such a value used to be
// left out of the request: TrueNAS kept the old one, and the apply failed.
func TestUpdate_sendsEmptiedArguments(t *testing.T) {
	id := map[string]interface{}{"id": 1}
	portal := tftypes.NewValue(tftypes.List{ElementType: tftypes.Object{AttributeTypes: map[string]tftypes.Type{"ip": tftypes.String, "port": tftypes.Number}}}, nil)
	for _, tc := range []struct {
		method  string
		new     func(*wsclient.Client) resource.Resource
		always  map[string]tftypes.Value
		emptied map[string]interface{} // what the server has to get
		answer  map[string]interface{}
	}{
		{"cronjob.update", func(c *wsclient.Client) resource.Resource { return &CronJobResource{client: c} }, nil, map[string]interface{}{"description": ""}, id},
		{"initshutdownscript.update", func(c *wsclient.Client) resource.Resource { return &InitScriptResource{client: c} }, nil, map[string]interface{}{"comment": "", "command": "", "script": ""}, id},
		{"iscsi.extent.update", func(c *wsclient.Client) resource.Resource { return &ISCSIExtentResource{client: c} }, nil, map[string]interface{}{"comment": ""}, id},
		{"iscsi.initiator.update", func(c *wsclient.Client) resource.Resource { return &ISCSIInitiatorResource{client: c} }, nil, map[string]interface{}{"comment": ""}, id},
		{"iscsi.portal.update", func(c *wsclient.Client) resource.Resource { return &ISCSIPortalResource{client: c} }, map[string]tftypes.Value{"listen": portal}, map[string]interface{}{"comment": ""}, id},
		{"iscsi.target.update", func(c *wsclient.Client) resource.Resource { return &ISCSITargetResource{client: c} }, nil, map[string]interface{}{"alias": nil}, id},
		{"rsynctask.update", func(c *wsclient.Client) resource.Resource { return &RsyncTaskResource{client: c} }, nil, map[string]interface{}{"desc": "", "remotepath": "", "remotemodule": nil}, id},
		{"sharing.nfs.update", func(c *wsclient.Client) resource.Resource { return &NFSShareResource{client: c} }, nil, map[string]interface{}{"comment": "", "maproot_user": nil, "maproot_group": nil, "mapall_user": nil, "mapall_group": nil}, id},
		{"sharing.smb.update", func(c *wsclient.Client) resource.Resource { return &SMBShareResource{client: c} }, nil, map[string]interface{}{"comment": ""}, id},
		{"staticroute.update", func(c *wsclient.Client) resource.Resource { return &StaticRouteResource{client: c} }, nil, map[string]interface{}{"description": ""}, id},
		{"tunable.update", func(c *wsclient.Client) resource.Resource { return &TunableResource{client: c} }, nil, map[string]interface{}{"comment": ""}, id},
		{"pool.dataset.update", func(c *wsclient.Client) resource.Resource { return &DatasetResource{client: c} }, nil, map[string]interface{}{"comments": "", "quota": 0.0, "refquota": 0.0}, map[string]interface{}{"id": "tank/a", "name": "tank/a", "pool": "tank"}},
		{"pool.dataset.update", func(c *wsclient.Client) resource.Resource { return &ZvolResource{client: c} }, nil, map[string]interface{}{"comments": ""}, map[string]interface{}{"id": "tank/a", "name": "tank/a", "pool": "tank", "type": "VOLUME"}},
	} {
		t.Run(tc.method, func(t *testing.T) {
			state, plan := map[string]tftypes.Value{"id": str("1")}, map[string]tftypes.Value{"id": str("1")}
			for k, v := range tc.always {
				state[k], plan[k] = v, v
			}
			for k, v := range tc.emptied {
				if state[k], plan[k] = str("old"), str(""); v == 0.0 {
					state[k], plan[k] = num(1<<30), num(0)
				}
			}
			sent, _ := sentOnUpdate(t, tc.method, tc.answer, tc.new, state, plan)
			for k, want := range tc.emptied {
				if got, ok := sent[k]; !ok || got != want {
					t.Errorf("%s: sent %v (in the request: %t), want %v", k, got, ok, want)
				}
			}
		})
	}
}

// ZFS gives a property that is set a local value. One that did not change is
// left alone, so an inherited value stays inherited.
func TestDatasetResource_Update_leavesUnchangedPropertiesAlone(t *testing.T) {
	values := func(sync string) map[string]tftypes.Value {
		return map[string]tftypes.Value{"id": str("tank/a"), "comments": str("same"), "quota": num(1 << 30), "refquota": num(0), "sync": str(sync)}
	}
	sent, _ := sentOnUpdate(t, "pool.dataset.update", map[string]interface{}{"id": "tank/a", "name": "tank/a", "pool": "tank"},
		func(c *wsclient.Client) resource.Resource { return &DatasetResource{client: c} }, values("STANDARD"), values("ALWAYS"))
	for _, k := range []string{"comments", "quota", "refquota"} {
		if got, ok := sent[k]; ok {
			t.Errorf("%s did not change and was sent as %v", k, got)
		}
	}
}

// TrueNAS reports an empty list for an argument that was left out. Terraform
// tells the two apart and fails the apply when the state has the empty list.
func TestCloudBackupResource_keepsLeftOutListsNull(t *testing.T) {
	ctx := context.Background()
	answer := map[string]interface{}{
		"id": 1, "path": "/mnt/tank/a", "credentials": map[string]interface{}{"id": 1}, "keep_last": 1,
		"attributes": map[string]interface{}{"bucket": "b", "folder": ""}, "include": []string{}, "exclude": []string{},
	}
	ts := wsclient.NewTestServer(t, func(context.Context, string, []interface{}) (interface{}, *wsclient.RPCError) { return answer, nil })
	c, err := ts.NewClient(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r := &CloudBackupResource{client: c}
	sch := schemaOf(t, ctx, r)
	resp := &resource.CreateResponse{State: primedStateV2(t, ctx, sch)}
	r.Create(ctx, resource.CreateRequest{Plan: planFromValues(t, ctx, sch, map[string]tftypes.Value{
		"path": str("/mnt/tank/a"), "credentials": num(1), "password": str("p"), "keep_last": num(1),
		"attributes_json": str(`{"bucket":"b","folder":""}`),
		"exclude":         tftypes.NewValue(tftypes.List{ElementType: tftypes.String}, []tftypes.Value{}),
	})}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	var got CloudBackupResourceModel
	if diags := resp.State.Get(ctx, &got); diags.HasError() {
		t.Fatal(diags)
	}
	if !got.Include.IsNull() {
		t.Errorf("include was left out, state has %s", got.Include)
	}
	if got.Exclude.IsNull() || len(got.Exclude.Elements()) != 0 {
		t.Errorf("exclude was [], state has %s", got.Exclude)
	}
}

func TestCloudSyncResource_Update_sendsEmptyValues(t *testing.T) {
	vals := func(description, attributes string) map[string]tftypes.Value {
		return map[string]tftypes.Value{
			"id": str("1"), "path": str("/mnt/tank/a"), "credentials": num(1), "direction": str("PUSH"), "transfer_mode": str("COPY"),
			"description": str(description), "attributes_json": str(attributes),
		}
	}
	answer := map[string]interface{}{"id": 1, "path": "/mnt/tank/a", "credentials": map[string]interface{}{"id": 1}, "direction": "PUSH", "transfer_mode": "COPY"}
	sent, _ := sentOnUpdate(t, "cloudsync.update", answer,
		func(c *wsclient.Client) resource.Resource { return &CloudSyncResource{client: c} },
		vals("old", `{"folder":"a"}`), vals("", `{}`))
	if got, ok := sent["description"]; !ok || got != "" {
		t.Errorf("description: sent %v (in the request: %t), want an empty string", got, ok)
	}
	// TrueNAS refuses this one, which is better than keeping the old value unsaid.
	if got, ok := sent["attributes"].(map[string]interface{}); !ok || len(got) != 0 {
		t.Errorf("attributes: sent %v, want an empty object", sent["attributes"])
	}
}

// TrueNAS 27.0 records the size of a file that was already there.
func TestNVMetNamespaceResource_filesizeComesFromTheServer(t *testing.T) {
	sch := schemaOf(t, context.Background(), &NVMetNamespaceResource{})
	a := sch.Schema.Attributes["filesize"]
	if !a.IsOptional() || !a.IsComputed() {
		t.Errorf("filesize: optional %t, computed %t, want both", a.IsOptional(), a.IsComputed())
	}
}

// TrueNAS sets what is missing from a schedule to its default, so an update
// that is about something else sends the time window too.
func TestSnapshotTaskResource_Update_sendsTheWindow(t *testing.T) {
	task := func(lifetime int) map[string]tftypes.Value {
		return map[string]tftypes.Value{
			"id": str("1"), "dataset": str("tank"), "lifetime_value": num(int64(lifetime)), "lifetime_unit": str("DAY"),
			"schedule_minute": str("0"), "schedule_hour": str("*"), "schedule_dom": str("*"), "schedule_month": str("*"), "schedule_dow": str("*"),
			"schedule_begin": str("09:00"), "schedule_end": str("17:00"),
		}
	}
	schedule := map[string]interface{}{"minute": "0", "hour": "*", "dom": "*", "month": "*", "dow": "*", "begin": "09:00", "end": "17:00"}
	sent, resp := sentOnUpdate(t, "pool.snapshottask.update",
		map[string]interface{}{"id": 1, "dataset": "tank", "lifetime_value": 2, "lifetime_unit": "DAY", "schedule": schedule},
		func(c *wsclient.Client) resource.Resource { return &SnapshotTaskResource{client: c} }, task(1), task(2))
	if !reflect.DeepEqual(sent["schedule"], schedule) {
		t.Errorf("sent %v, want %v", sent["schedule"], schedule)
	}
	var begin types.String
	resp.State.GetAttribute(context.Background(), path.Root("schedule_begin"), &begin)
	if begin.ValueString() != "09:00" {
		t.Errorf("schedule_begin in the state: %s", begin)
	}
}
