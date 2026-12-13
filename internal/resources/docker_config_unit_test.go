package resources

import (
	"context"
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/PjSalty/terraform-provider-truenas/internal/wsclient"
)

// dockerServer stands in for the apps service of a TrueNAS. It refuses what
// the real one refuses: a key its version does not know, a mirror listed twice
// and a migration without two pools. It stores URLs and networks the way
// TrueNAS writes them.
type dockerServer struct {
	version string
	config  map[string]interface{}
	body    string // the last request body
	updates int
	refuse  bool
}

func newDockerServer(version string) *dockerServer {
	s := &dockerServer{version: version, config: map[string]interface{}{
		"id": 1, "pool": nil, "dataset": nil, "enable_image_updates": true, "cidr_v6": "fdd0::/64",
		"address_pools": []interface{}{
			map[string]interface{}{"base": "172.17.0.0/12", "size": 24},
			map[string]interface{}{"base": "fdd0::/48", "size": 64},
		},
		"nvidia": false,
	}}
	if version == "27.0.0" {
		s.config["registry_mirrors"] = []interface{}{}
	} else {
		s.config["secure_registry_mirrors"] = []interface{}{}
		s.config["insecure_registry_mirrors"] = []interface{}{}
	}
	return s
}

// stored is how TrueNAS writes a URL or network it was given.
func stored(v interface{}) interface{} {
	switch t := v.(type) {
	case []interface{}:
		out := make([]interface{}, 0, len(t))
		for _, item := range t {
			out = append(out, stored(item))
		}
		return out
	case map[string]interface{}:
		out := map[string]interface{}{}
		for k, item := range t {
			out[k] = stored(item)
		}
		return out
	case string:
		t = strings.ToLower(t)
		if strings.HasPrefix(t, "http") && strings.Count(t, "/") == 2 {
			t += "/"
		}
		return t
	}
	return v
}

func (s *dockerServer) handle(_ context.Context, method string, params []interface{}) (interface{}, *wsclient.RPCError) {
	refused := func(message string) (interface{}, *wsclient.RPCError) {
		return nil, &wsclient.RPCError{Code: wsclient.CodeMethodCallError, Message: message}
	}
	switch {
	case method == "system.info":
		return map[string]interface{}{"version": "TrueNAS-" + s.version}, nil
	case method == "core.get_jobs":
		return []interface{}{map[string]interface{}{"id": 9, "state": "SUCCESS", "result": maps.Clone(s.config)}}, nil
	case s.refuse:
		return refused("[EINVAL] nope")
	case method == "docker.config":
		return maps.Clone(s.config), nil
	case method != "docker.update":
		return refused("no such method " + method)
	}

	s.updates++
	body, _ := params[0].(map[string]interface{})
	b, _ := json.Marshal(body)
	s.body = string(b)
	if body["migrate_applications"] == true && (s.config["pool"] == nil || body["pool"] == nil || body["pool"] == s.config["pool"]) {
		return refused("[EINVAL] docker_update.migrate_applications: not possible")
	}
	delete(body, "migrate_applications")
	seen := map[interface{}]bool{}
	for key, value := range body {
		if _, known := s.config[key]; !known {
			return refused("[EINVAL] docker_update." + key + ": Extra inputs are not permitted")
		}
		if list, ok := stored(value).([]interface{}); ok && strings.HasSuffix(key, "registry_mirrors") {
			for _, mirror := range list {
				if m, ok := mirror.(map[string]interface{}); ok {
					mirror = m["url"]
				}
				if seen[mirror] {
					return refused("[EINVAL] docker_update." + key + ": Duplicate registry mirror")
				}
				seen[mirror] = true
			}
		}
		if key == "pool" {
			s.config[key] = value
		} else {
			s.config[key] = stored(value)
		}
	}
	return 9, nil
}

type (
	testPool struct {
		base string
		size int64
	}
	testMirror struct {
		url      string
		insecure bool
	}
)

func poolList(pools ...testPool) tftypes.Value {
	typ := dockerAddressPoolType.TerraformType(context.Background())
	items := make([]tftypes.Value, 0, len(pools))
	for _, p := range pools {
		items = append(items, tftypes.NewValue(typ, map[string]tftypes.Value{"base": str(p.base), "size": num(p.size)}))
	}
	return tftypes.NewValue(tftypes.List{ElementType: typ}, items)
}

func mirrorList(mirrors ...testMirror) tftypes.Value {
	typ := dockerRegistryMirrorType.TerraformType(context.Background())
	items := make([]tftypes.Value, 0, len(mirrors))
	for _, m := range mirrors {
		items = append(items, tftypes.NewValue(typ, map[string]tftypes.Value{"url": str(m.url), "insecure": flag(m.insecure)}))
	}
	return tftypes.NewValue(tftypes.List{ElementType: typ}, items)
}

// dockerUnset is a plan with nothing configured: TrueNAS keeps what it has.
var dockerUnset = map[string]tftypes.Value{
	"id": unknownOf(tftypes.String), "pool": unknownOf(tftypes.String), "migrate_applications": flag(false),
	"enable_image_updates": unknownOf(tftypes.Bool), "cidr_v6": unknownOf(tftypes.String), "nvidia": unknownOf(tftypes.Bool),
	"address_pools":    unknownOf(poolList().Type()),
	"registry_mirrors": unknownOf(mirrorList().Type()),
}

func TestDockerConfigResource_requests(t *testing.T) {
	ctx := context.Background()
	mixed := mirrorList(testMirror{"https://b.example.com", false}, testMirror{"http://lan.example.com:5000", true}, testMirror{"https://a.example.com/v2/", false})

	for name, tc := range map[string]struct {
		version string
		current map[string]interface{} // what the server has, where it is not the default
		plan    map[string]tftypes.Value
		want    string // the request body, empty when nothing may be sent
	}{
		"nothing configured": {version: "27.0.0", current: map[string]interface{}{
			"pool": "tank", "enable_image_updates": true, "cidr_v6": "fdd1::/64", "nvidia": true,
			"registry_mirrors": []interface{}{map[string]interface{}{"url": "https://a.example.com/", "insecure": false}},
		}},
		"nothing configured on 25.10": {version: "25.10.8", current: map[string]interface{}{
			"pool": "tank", "nvidia": true, "secure_registry_mirrors": []interface{}{"https://a.example.com/"},
		}},
		"the values it has": {version: "27.0.0", plan: map[string]tftypes.Value{
			"pool": str(""), "enable_image_updates": flag(true), "cidr_v6": str("fdd0::/64"), "registry_mirrors": mirrorList(),
			"address_pools": poolList(testPool{"172.17.0.0/12", 24}, testPool{"fdd0::/48", 64}),
		}},
		"the same networks in another spelling": {version: "27.0.0", plan: map[string]tftypes.Value{
			"cidr_v6": str("FDD0:0::/64"), "address_pools": poolList(testPool{"172.17.0.0/12", 24}, testPool{"FDD0:0::/48", 64}),
		}},
		"a pool":    {"27.0.0", nil, map[string]tftypes.Value{"pool": str("tank")}, `{"pool":"tank"}`},
		"no pool":   {"27.0.0", map[string]interface{}{"pool": "tank"}, map[string]tftypes.Value{"pool": str("")}, `{"pool":null}`},
		"same pool": {"27.0.0", map[string]interface{}{"pool": "tank"}, map[string]tftypes.Value{"pool": str("tank"), "migrate_applications": flag(true)}, ""},
		"another pool": {"27.0.0", map[string]interface{}{"pool": "tank"}, map[string]tftypes.Value{"pool": str("ssd")},
			`{"pool":"ssd"}`},
		"another pool with the apps": {"27.0.0", map[string]interface{}{"pool": "tank"},
			map[string]tftypes.Value{"pool": str("ssd"), "migrate_applications": flag(true)}, `{"migrate_applications":true,"pool":"ssd"}`},
		"no apps to take along": {"27.0.0", nil, map[string]tftypes.Value{"pool": str("ssd"), "migrate_applications": flag(true)},
			`{"pool":"ssd"}`},
		"nowhere to take the apps": {"27.0.0", map[string]interface{}{"pool": "tank"},
			map[string]tftypes.Value{"pool": str(""), "migrate_applications": flag(true)}, `{"pool":null}`},
		"image updates off": {"27.0.0", nil, map[string]tftypes.Value{"enable_image_updates": flag(false)}, `{"enable_image_updates":false}`},
		"another size": {"27.0.0", nil, map[string]tftypes.Value{"address_pools": poolList(testPool{"172.17.0.0/12", 26}, testPool{"fdd0::/48", 64})},
			`{"address_pools":[{"base":"172.17.0.0/12","size":26},{"base":"fdd0::/48","size":64}]}`},
		"another range": {"27.0.0", nil, map[string]tftypes.Value{"address_pools": poolList(testPool{"10.200.0.0/16", 24})},
			`{"address_pools":[{"base":"10.200.0.0/16","size":24}]}`},
		"another ipv6 network": {"27.0.0", nil, map[string]tftypes.Value{"cidr_v6": str("fdd1::/64")}, `{"cidr_v6":"fdd1::/64"}`},
		"mirrors": {"27.0.0", nil, map[string]tftypes.Value{"registry_mirrors": mixed},
			`{"registry_mirrors":[{"insecure":false,"url":"https://b.example.com"},{"insecure":true,"url":"http://lan.example.com:5000"},{"insecure":false,"url":"https://a.example.com/v2/"}]}`},
		"mirrors on 25.10": {"25.10.8", nil, map[string]tftypes.Value{"registry_mirrors": mixed},
			`{"insecure_registry_mirrors":["http://lan.example.com:5000"],"secure_registry_mirrors":["https://b.example.com","https://a.example.com/v2/"]}`},
		"no more mirrors": {"27.0.0",
			map[string]interface{}{"registry_mirrors": []interface{}{map[string]interface{}{"url": "https://a.example.com/", "insecure": false}}},
			map[string]tftypes.Value{"registry_mirrors": mirrorList()}, `{"registry_mirrors":[]}`},
		"no more mirrors on 25.10": {"25.10.8", map[string]interface{}{"secure_registry_mirrors": []interface{}{"https://a.example.com/"}},
			map[string]tftypes.Value{"registry_mirrors": mirrorList()}, `{"insecure_registry_mirrors":[],"secure_registry_mirrors":[]}`},
		"a mirror becomes insecure": {"25.10.8", map[string]interface{}{"secure_registry_mirrors": []interface{}{"https://a.example.com/"}},
			map[string]tftypes.Value{"registry_mirrors": mirrorList(testMirror{"https://a.example.com", true})},
			`{"insecure_registry_mirrors":["https://a.example.com"],"secure_registry_mirrors":[]}`},
		"nvidia on 25.10": {"25.10.8", nil, map[string]tftypes.Value{"nvidia": flag(true)}, `{"nvidia":true}`},
	} {
		t.Run(name, func(t *testing.T) {
			srv := newDockerServer(tc.version)
			maps.Copy(srv.config, tc.current)
			before := maps.Clone(srv.config)
			r := &DockerConfigResource{client: newWSTestClient(ctx, t, srv.handle)}
			sch := schemaOf(t, ctx, r)
			plan := tfsdk.Plan{Schema: sch.Schema, Raw: rawFromValues(t, ctx, sch, changed(dockerUnset, tc.plan))}
			empty := tfsdk.State{Schema: sch.Schema, Raw: rawFromValues(t, ctx, sch, nil)}

			updated := &resource.UpdateResponse{State: empty}
			r.Update(ctx, resource.UpdateRequest{Plan: plan, State: empty}, updated)
			if updated.Diagnostics.HasError() || srv.body != tc.want {
				t.Errorf("Update sent %s\nwant %s\n%v", srv.body, tc.want, updated.Diagnostics)
			}
			srv.config, srv.body, srv.updates = before, "", 0
			created := &resource.CreateResponse{State: empty}
			r.Create(ctx, resource.CreateRequest{Plan: plan}, created)
			if created.Diagnostics.HasError() || srv.body != tc.want {
				t.Errorf("Create sent %s\nwant %s\n%v", srv.body, tc.want, created.Diagnostics)
			}

			// A read keeps every configured value the way it was written, and
			// an apply of the same plan finds nothing left to change.
			read := &resource.ReadResponse{State: created.State}
			r.Read(ctx, resource.ReadRequest{State: created.State}, read)
			var values map[string]tftypes.Value
			if err := read.State.Raw.As(&values); err != nil || read.Diagnostics.HasError() {
				t.Fatalf("Read: %v %v", err, read.Diagnostics)
			}
			for attribute, want := range tc.plan {
				if !values[attribute].Equal(want) {
					t.Errorf("%s = %s, want %s", attribute, values[attribute], want)
				}
			}
			if !read.State.Raw.IsFullyKnown() || !values["id"].Equal(str("docker_config")) || values["nvidia"].IsNull() != (tc.version == "27.0.0") {
				t.Errorf("state = %s", read.State.Raw)
			}
			updates := srv.updates
			again := &resource.UpdateResponse{State: read.State}
			r.Update(ctx, resource.UpdateRequest{Plan: plan, State: read.State}, again)
			if again.Diagnostics.HasError() || srv.updates != updates {
				t.Errorf("the second apply sent %s, %v", srv.body, again.Diagnostics)
			}
		})
	}
}

// A change made outside Terraform has to show up in state.
func TestDockerConfigResource_readsDrift(t *testing.T) {
	ctx := context.Background()
	mirror := func(url string, insecure bool) interface{} {
		return map[string]interface{}{"url": url, "insecure": insecure}
	}
	configured := map[string]tftypes.Value{
		"pool": str("tank"), "migrate_applications": flag(true), "enable_image_updates": flag(true), "cidr_v6": str("fdd0::/64"),
		"address_pools":    poolList(testPool{"172.17.0.0/12", 24}),
		"registry_mirrors": mirrorList(testMirror{"https://a.example.com", false}, testMirror{"http://b.example.com", true}),
	}
	for name, tc := range map[string]struct {
		version string
		server  map[string]interface{}
		want    map[string]tftypes.Value
	}{
		"everything": {"27.0.0",
			map[string]interface{}{"pool": nil, "enable_image_updates": false, "cidr_v6": "fdd1::/64",
				"address_pools":    []interface{}{map[string]interface{}{"base": "10.0.0.0/8", "size": 24}},
				"registry_mirrors": []interface{}{mirror("https://c.example.com/", true)}},
			map[string]tftypes.Value{"pool": str(""), "enable_image_updates": flag(false), "cidr_v6": str("fdd1::/64"),
				"address_pools":    poolList(testPool{"10.0.0.0/8", 24}),
				"registry_mirrors": mirrorList(testMirror{"https://c.example.com/", true})}},
		"the order of the mirrors": {"27.0.0",
			map[string]interface{}{"registry_mirrors": []interface{}{mirror("http://b.example.com/", true), mirror("https://a.example.com/", false)}},
			map[string]tftypes.Value{"registry_mirrors": mirrorList(testMirror{"http://b.example.com/", true}, testMirror{"https://a.example.com/", false})}},
		// 25.10 has no order between secure and insecure mirrors to compare.
		"no order on 25.10": {"25.10.8",
			map[string]interface{}{"secure_registry_mirrors": []interface{}{"https://a.example.com/"}, "insecure_registry_mirrors": []interface{}{"http://b.example.com/"}},
			map[string]tftypes.Value{"registry_mirrors": configured["registry_mirrors"]}},
		"another mirror on 25.10": {"25.10.8",
			map[string]interface{}{"secure_registry_mirrors": []interface{}{"https://c.example.com/"}, "insecure_registry_mirrors": []interface{}{"http://b.example.com/"}},
			map[string]tftypes.Value{"registry_mirrors": mirrorList(testMirror{"http://b.example.com/", true}, testMirror{"https://c.example.com/", false})}},
	} {
		t.Run(name, func(t *testing.T) {
			srv := newDockerServer(tc.version)
			maps.Copy(srv.config, tc.server)
			r := &DockerConfigResource{client: newWSTestClient(ctx, t, srv.handle)}
			sch := schemaOf(t, ctx, r)
			state := tfsdk.State{Schema: sch.Schema, Raw: rawFromValues(t, ctx, sch, configured)}
			read := &resource.ReadResponse{State: state}
			r.Read(ctx, resource.ReadRequest{State: state}, read)
			var values map[string]tftypes.Value
			if err := read.State.Raw.As(&values); err != nil || read.Diagnostics.HasError() {
				t.Fatalf("Read: %v %v", err, read.Diagnostics)
			}
			// migrate_applications is not stored by TrueNAS.
			for attribute, want := range changed(tc.want, map[string]tftypes.Value{"migrate_applications": flag(true)}) {
				if !values[attribute].Equal(want) {
					t.Errorf("%s = %s, want %s", attribute, values[attribute], want)
				}
			}
		})
	}
}

func TestDockerConfigResource_nvidiaMovedIn27(t *testing.T) {
	ctx := context.Background()
	srv := newDockerServer("27.0.0")
	r := &DockerConfigResource{client: newWSTestClient(ctx, t, srv.handle)}
	sch := schemaOf(t, ctx, r)
	resp := &resource.CreateResponse{State: tfsdk.State{Schema: sch.Schema, Raw: rawFromValues(t, ctx, sch, nil)}}
	r.Create(ctx, resource.CreateRequest{Plan: tfsdk.Plan{Schema: sch.Schema,
		Raw: rawFromValues(t, ctx, sch, changed(dockerUnset, map[string]tftypes.Value{"nvidia": flag(false), "pool": str("tank")}))}}, resp)
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics[0].Detail(), "truenas_system_advanced") || srv.updates != 0 {
		t.Errorf("%d updates, %v", srv.updates, resp.Diagnostics)
	}
}

func TestDockerConfigResource_errorsSurface(t *testing.T) {
	ctx := context.Background()
	srv := newDockerServer("27.0.0")
	r := &DockerConfigResource{client: newWSTestClient(ctx, t, srv.handle)}
	sch := schemaOf(t, ctx, r)
	null := func(list tftypes.Value) tftypes.Value {
		typ, _ := list.Type().(tftypes.List)
		return tftypes.NewValue(typ, []tftypes.Value{tftypes.NewValue(typ.ElementType, nil)})
	}
	for name, tc := range map[string]struct {
		raw    tftypes.Value
		refuse bool
	}{
		"refused by the server":  {raw: rawFromValues(t, ctx, sch, dockerUnset), refuse: true},
		"undecodable":            {raw: tftypes.NewValue(tftypes.String, "not-an-object")},
		"null in address_pools":  {raw: rawFromValues(t, ctx, sch, changed(dockerUnset, map[string]tftypes.Value{"address_pools": null(poolList())}))},
		"null in the mirrors":    {raw: rawFromValues(t, ctx, sch, changed(dockerUnset, map[string]tftypes.Value{"registry_mirrors": null(mirrorList())}))},
		"a mirror that is twice": {raw: rawFromValues(t, ctx, sch, changed(dockerUnset, map[string]tftypes.Value{"registry_mirrors": mirrorList(testMirror{"https://a.example.com", false}, testMirror{"https://a.example.com/", true})}))},
	} {
		t.Run(name, func(t *testing.T) {
			srv.refuse = tc.refuse
			state, plan := tfsdk.State{Schema: sch.Schema, Raw: tc.raw}, tfsdk.Plan{Schema: sch.Schema, Raw: tc.raw}
			created := &resource.CreateResponse{State: state}
			r.Create(ctx, resource.CreateRequest{Plan: plan}, created)
			updated := &resource.UpdateResponse{State: state}
			r.Update(ctx, resource.UpdateRequest{Plan: plan, State: state}, updated)
			if !created.Diagnostics.HasError() || !updated.Diagnostics.HasError() {
				t.Errorf("Create: %v, Update: %v", created.Diagnostics, updated.Diagnostics)
			}
			if tc.refuse || name == "undecodable" {
				read := &resource.ReadResponse{State: state}
				if r.Read(ctx, resource.ReadRequest{State: state}, read); !read.Diagnostics.HasError() {
					t.Error("Read reported no error")
				}
			}
		})
	}
}

// Destroying the resource must not touch the apps service.
func TestDockerConfigResource_deleteChangesNothing(t *testing.T) {
	ctx := context.Background()
	srv := newDockerServer("27.0.0")
	r := &DockerConfigResource{client: newWSTestClient(ctx, t, srv.handle)}
	sch := schemaOf(t, ctx, r)
	state := tfsdk.State{Schema: sch.Schema, Raw: rawFromValues(t, ctx, sch, map[string]tftypes.Value{"id": str("docker_config"), "pool": str("tank")})}
	resp := &resource.DeleteResponse{State: state}
	r.Delete(ctx, resource.DeleteRequest{State: state}, resp)
	if resp.Diagnostics.HasError() || srv.updates != 0 {
		t.Errorf("%d updates, %v", srv.updates, resp.Diagnostics)
	}
}

func TestDockerConfigResource_importID(t *testing.T) {
	ctx := context.Background()
	r := &DockerConfigResource{}
	sch := schemaOf(t, ctx, r)
	for id, ok := range map[string]bool{"docker_config": true, "1": false} {
		resp := &resource.ImportStateResponse{State: tfsdk.State{Schema: sch.Schema, Raw: rawFromValues(t, ctx, sch, nil)}}
		r.ImportState(ctx, resource.ImportStateRequest{ID: id}, resp)
		if resp.Diagnostics.HasError() == ok {
			t.Errorf("import %q: %v", id, resp.Diagnostics)
		}
	}
}

// A mirror that is not known yet cannot be judged, and must not hide the next.
func TestDockerConfigResource_validatesAfterAnUnknownMirror(t *testing.T) {
	ctx := context.Background()
	r := &DockerConfigResource{}
	sch := schemaOf(t, ctx, r)
	known := mirrorList(testMirror{"http://b.example.com", false})
	var items []tftypes.Value
	if err := known.As(&items); err != nil {
		t.Fatal(err)
	}
	mirrors := tftypes.NewValue(known.Type(), append([]tftypes.Value{unknownOf(items[0].Type())}, items...))
	resp := &resource.ValidateConfigResponse{}
	r.ValidateConfig(ctx, resource.ValidateConfigRequest{Config: tfsdk.Config{Schema: sch.Schema,
		Raw: rawFromValues(t, ctx, sch, map[string]tftypes.Value{"registry_mirrors": mirrors})}}, resp)
	want := diag.NewAttributeErrorDiagnostic(path.Root("registry_mirrors").AtListIndex(1), "Invalid Registry Mirror",
		"http://b.example.com uses plain HTTP, so it needs insecure = true.")
	if len(resp.Diagnostics) != 1 || !resp.Diagnostics[0].Equal(want) {
		t.Errorf("diagnostics: %v", resp.Diagnostics)
	}
}

func TestCanonicalURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://Mirror.Example.com":     "https://mirror.example.com/",
		"https://mirror.example.com:443": "https://mirror.example.com/",
		"http://mirror.example.com:80/":  "http://mirror.example.com/",
		"http://mirror.example.com:443":  "http://mirror.example.com:443/",
		"https://mirror.example.com/V2/": "https://mirror.example.com/V2/",
		"https://mirror.example.com/%zz": "https://mirror.example.com/%zz", // not a URL: TrueNAS says so
	} {
		if got := canonicalURL(in); got != want {
			t.Errorf("canonicalURL(%q) = %q, want %q", in, got, want)
		}
	}
}
