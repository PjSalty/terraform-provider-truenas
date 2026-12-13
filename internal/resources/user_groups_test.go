package resources

import (
	"context"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/PjSalty/terraform-provider-truenas/internal/wsclient"
)

const (
	builtinUsersID = 41
	webshareID     = 42
)

// userServer stores one account and treats its groups the way TrueNAS does:
// a create with smb adds builtin_users, an update stores the list it gets, and
// every write makes truenas_webshare follow the webshare setting.
type userServer struct {
	user map[string]interface{}
	sent map[string]interface{} // the last create or update
	fail string                 // this method answers with an error
}

func (s *userServer) write(values map[string]interface{}, create bool) map[string]interface{} {
	s.sent = values
	for k, v := range values {
		s.user[k] = v
	}
	groups, _ := s.user["groups"].([]interface{})
	groups = slices.Clone(groups)
	if create && s.user["smb"] == true {
		groups = append(groups, float64(builtinUsersID))
	}
	groups = slices.DeleteFunc(groups, func(g interface{}) bool { return g == float64(webshareID) })
	if s.user["webshare"] == true {
		groups = append(groups, float64(webshareID))
	}
	s.user["groups"] = groups
	return s.user
}

func (s *userServer) client(ctx context.Context, t *testing.T) *wsclient.Client {
	t.Helper()
	if s.user == nil {
		s.user = map[string]interface{}{
			"id": 1, "uid": 1000, "username": "anna", "full_name": "Anna",
			"home": "/var/empty", "shell": "/usr/sbin/nologin", "smb": false, "webshare": false,
			"group":  map[string]interface{}{"id": 100, "bsdgrp_gid": 100},
			"groups": []interface{}{}, "sudo_commands": []interface{}{},
		}
	}
	return newWSTestClient(ctx, t, func(_ context.Context, method string, params []interface{}) (interface{}, *wsclient.RPCError) {
		if method == s.fail {
			return nil, &wsclient.RPCError{Code: -32001, Message: "refused"}
		}
		switch method {
		case "system.info":
			return map[string]interface{}{"version": "TrueNAS-27.0.0"}, nil
		case "group.query":
			filters, _ := params[0].([]interface{})
			byName, _ := filters[0].([]interface{})
			names, _ := byName[2].([]interface{})
			found := []interface{}{}
			for _, name := range names {
				switch name {
				case "builtin_users":
					found = append(found, map[string]interface{}{"id": builtinUsersID, "name": name})
				case "truenas_webshare":
					found = append(found, map[string]interface{}{"id": webshareID, "name": name})
				}
			}
			return found, nil
		case "user.create":
			values, _ := params[0].(map[string]interface{})
			return s.write(values, true), nil
		case "user.update":
			values, _ := params[1].(map[string]interface{})
			return s.write(values, false), nil
		case "user.get_instance":
			return s.user, nil
		}
		return nil, &wsclient.RPCError{Code: wsclient.CodeMethodNotFound, Message: method}
	})
}

// memberships returns the groups the account has on the server, in order.
func (s *userServer) memberships() []int64 {
	groups, _ := s.user["groups"].([]interface{})
	ids := make([]int64, 0, len(groups))
	for _, g := range groups {
		id, _ := g.(float64)
		ids = append(ids, int64(id))
	}
	slices.Sort(ids)
	return ids
}

func userValues(smb, webshare bool, email, key string, groups ...int) map[string]tftypes.Value {
	ids := make([]tftypes.Value, 0, len(groups))
	for _, g := range groups {
		ids = append(ids, tftypes.NewValue(tftypes.Number, g))
	}
	return map[string]tftypes.Value{
		"id": str("1"), "username": str("anna"), "full_name": str("Anna"), "password": str("secret"),
		"email": str(email), "sshpubkey": str(key),
		"smb":      tftypes.NewValue(tftypes.Bool, smb),
		"webshare": tftypes.NewValue(tftypes.Bool, webshare),
		"groups":   tftypes.NewValue(tftypes.Set{ElementType: tftypes.Number}, ids),
		"sudo_commands": tftypes.NewValue(tftypes.List{ElementType: tftypes.String},
			[]tftypes.Value{str("/usr/bin/true")}),
	}
}

// What an apply plans for groups is what has to be in state after it, whatever
// TrueNAS adds, and the account keeps what TrueNAS added.
func TestUserResource_automaticGroups(t *testing.T) {
	ctx := context.Background()
	s := &userServer{}
	r := &UserResource{client: s.client(ctx, t)}
	sch := schemaOf(t, ctx, r)

	check := func(step string, raw tftypes.Value, planned, onServer []int64) {
		t.Helper()
		assertGroupsConsistent(t, step, true, planned, groupsFromRaw(t, raw))
		if got := s.memberships(); !slices.Equal(got, onServer) {
			t.Errorf("%s: the account is in %v, want %v", step, got, onServer)
		}
	}

	cResp := &resource.CreateResponse{State: tfsdk.State{Schema: sch.Schema}}
	r.Create(ctx, resource.CreateRequest{Plan: planFromValues(t, ctx, sch, userValues(true, true, "", "", 7, builtinUsersID))}, cResp)
	if cResp.Diagnostics.HasError() {
		t.Fatalf("Create: %v", cResp.Diagnostics)
	}
	// One of the two automatic groups is named in the configuration, one is not.
	check("create", cResp.State.Raw, []int64{7, builtinUsersID}, []int64{7, builtinUsersID, webshareID})
	if cmds, _ := s.sent["sudo_commands"].([]interface{}); len(cmds) != 1 || cmds[0] != "/usr/bin/true" {
		t.Errorf("the create sent the sudo commands %v", s.sent["sudo_commands"])
	}

	state := cResp.State
	for _, step := range []struct {
		name          string
		smb, webshare bool
		groups        []int
		onServer      []int64
	}{
		{"another group", true, true, []int{8}, []int64{8, builtinUsersID, webshareID}},
		{"no groups", true, true, nil, []int64{builtinUsersID, webshareID}},
		{"named in the configuration", true, true, []int{8, builtinUsersID}, []int64{8, builtinUsersID, webshareID}},
		{"left out again", true, true, []int{8}, []int64{8, builtinUsersID, webshareID}},
		{"WebShare off", true, false, []int{8}, []int64{8, builtinUsersID}},
		{"SMB off", false, false, []int{8}, []int64{8}},
		{"SMB on for an existing account", true, false, []int{8}, []int64{8}},
		{"and named", true, false, []int{8, builtinUsersID}, []int64{8, builtinUsersID}},
	} {
		planned := make([]int64, 0, len(step.groups))
		for _, g := range step.groups {
			planned = append(planned, int64(g))
		}
		uResp := &resource.UpdateResponse{State: state}
		r.Update(ctx, resource.UpdateRequest{
			State: state,
			Plan:  planFromValues(t, ctx, sch, userValues(step.smb, step.webshare, "", "", step.groups...)),
		}, uResp)
		if uResp.Diagnostics.HasError() {
			t.Fatalf("%s: %v", step.name, uResp.Diagnostics)
		}
		check(step.name, uResp.State.Raw, planned, step.onServer)

		rResp := &resource.ReadResponse{State: uResp.State}
		r.Read(ctx, resource.ReadRequest{State: uResp.State}, rResp)
		if rResp.Diagnostics.HasError() {
			t.Fatalf("%s, refresh: %v", step.name, rResp.Diagnostics)
		}
		check(step.name+", refresh", rResp.State.Raw, planned, step.onServer)
		state = rResp.State
	}
}

// An import has no groups in state yet. The ones TrueNAS added stay out, and a
// group somebody else put the account in shows up.
func TestUserResource_importedGroups(t *testing.T) {
	ctx := context.Background()
	s := &userServer{}
	r := &UserResource{client: s.client(ctx, t)}
	s.user["smb"] = true
	s.user["groups"] = []interface{}{float64(builtinUsersID), float64(9)}
	sch := schemaOf(t, ctx, r)

	st := stateFromValues(t, ctx, sch, map[string]tftypes.Value{"id": str("1")})
	resp := &resource.ReadResponse{State: st}
	r.Read(ctx, resource.ReadRequest{State: st}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("Read: %v", resp.Diagnostics)
	}
	assertGroupsConsistent(t, "import", true, []int64{9}, groupsFromRaw(t, resp.State.Raw))
}

// A value removed from the configuration is removed on the server. TrueNAS
// refuses an empty email address, so clearing one takes a null.
func TestUserResource_updateClears(t *testing.T) {
	ctx := context.Background()
	s := &userServer{}
	r := &UserResource{client: s.client(ctx, t)}
	sch := schemaOf(t, ctx, r)

	state := stateFromValues(t, ctx, sch, userValues(false, false, "", ""))
	for _, step := range []struct {
		email, key string
		groups     []int
	}{
		{"anna@example.com", "ssh-ed25519 AAAA anna", []int{7, 8}},
		{"", "", nil},
	} {
		resp := &resource.UpdateResponse{State: state}
		r.Update(ctx, resource.UpdateRequest{
			State: state,
			Plan:  planFromValues(t, ctx, sch, userValues(false, false, step.email, step.key, step.groups...)),
		}, resp)
		if resp.Diagnostics.HasError() {
			t.Fatalf("Update: %v", resp.Diagnostics)
		}
		state = resp.State
	}
	for _, key := range []string{"email", "sshpubkey"} {
		if v, ok := s.sent[key]; !ok || v != nil {
			t.Errorf("%s was sent as %v (sent: %t), want null", key, v, ok)
		}
	}
	if got := s.memberships(); len(got) != 0 {
		t.Errorf("the account is still in %v", got)
	}
}

// Looking up the groups can fail. The create then has not happened, so there
// is no account that Terraform does not know about.
func TestUserResource_callFails(t *testing.T) {
	ctx := context.Background()
	for _, method := range []string{"group.query", "user.get_instance", "user.create"} {
		s := &userServer{fail: method}
		r := &UserResource{client: s.client(ctx, t)}
		s.user["smb"] = true
		sch := schemaOf(t, ctx, r)
		values := userValues(true, false, "", "")
		st := stateFromValues(t, ctx, sch, values)

		if method != "user.create" {
			uResp := &resource.UpdateResponse{State: st}
			r.Update(ctx, resource.UpdateRequest{State: st, Plan: planFromValues(t, ctx, sch, values)}, uResp)
			if !uResp.Diagnostics.HasError() {
				t.Errorf("%s failed and Update reported nothing", method)
			}
			rResp := &resource.ReadResponse{State: st}
			r.Read(ctx, resource.ReadRequest{State: st}, rResp)
			if !rResp.Diagnostics.HasError() {
				t.Errorf("%s failed and Read reported nothing", method)
			}
		}
		if method != "user.get_instance" {
			cResp := &resource.CreateResponse{State: tfsdk.State{Schema: sch.Schema}}
			r.Create(ctx, resource.CreateRequest{Plan: planFromValues(t, ctx, sch, values)}, cResp)
			if !cResp.Diagnostics.HasError() {
				t.Errorf("%s failed and Create reported nothing", method)
			}
		}
		if s.sent != nil {
			t.Errorf("%s failed and the account was written anyway: %v", method, s.sent)
		}
	}
}
