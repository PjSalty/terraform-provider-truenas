package resources_test

// Plan-level tests for truenas_docker_config, on the planner of
// replication_plan_test.go.

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// dockerMirrors builds registry_mirrors. A field that is not given is null, as
// in a configuration that leaves it out.
func dockerMirrors(p resourcePlanner, mirrors ...map[string]tftypes.Value) tftypes.Value {
	list, _ := p.typ.AttributeTypes["registry_mirrors"].(tftypes.List)
	items := make([]tftypes.Value, 0, len(mirrors))
	for _, m := range mirrors {
		full := map[string]tftypes.Value{"url": tftypes.NewValue(tftypes.String, nil), "insecure": tftypes.NewValue(tftypes.Bool, nil)}
		for name, v := range m {
			full[name] = v
		}
		items = append(items, tftypes.NewValue(list.ElementType, full))
	}
	return tftypes.NewValue(list, items)
}

func TestDockerConfigPlan_poolChangeWarns(t *testing.T) {
	ctx := context.Background()
	p := newResourcePlanner(ctx, t, "truenas_docker_config")
	on := func(pool string) map[string]tftypes.Value {
		return map[string]tftypes.Value{"id": tfString("docker_config"), "pool": tfString(pool), "migrate_applications": tfBool(false)}
	}
	for name, tc := range map[string]struct {
		state, config map[string]tftypes.Value
		warns         bool
	}{
		"first pool":                 {on(""), map[string]tftypes.Value{"pool": tfString("tank")}, false},
		"same pool":                  {on("tank"), map[string]tftypes.Value{"pool": tfString("tank"), "enable_image_updates": tfBool(false)}, false},
		"not configured":             {on("tank"), map[string]tftypes.Value{"enable_image_updates": tfBool(false)}, false},
		"another pool":               {on("tank"), map[string]tftypes.Value{"pool": tfString("ssd")}, true},
		"another pool with the apps": {on("tank"), map[string]tftypes.Value{"pool": tfString("ssd"), "migrate_applications": tfBool(true)}, false},
		"no pool":                    {on("tank"), map[string]tftypes.Value{"pool": tfString("")}, true},
		"no pool to migrate to":      {on("tank"), map[string]tftypes.Value{"pool": tfString(""), "migrate_applications": tfBool(true)}, true},
		"not known yet":              {on("tank"), map[string]tftypes.Value{"pool": tftypes.NewValue(tftypes.String, tftypes.UnknownValue)}, false},
		"create":                     {nil, map[string]tftypes.Value{"pool": tfString("ssd")}, false},
	} {
		t.Run(name, func(t *testing.T) {
			resp := p.respond(ctx, t, tc.state, tc.config, nil)
			var got []string
			for _, d := range resp.Diagnostics {
				if d.Severity != tfprotov6.DiagnosticSeverityWarning {
					t.Errorf("unexpected error: %s: %s", d.Summary, d.Detail)
				}
				got = append(got, d.Detail)
			}
			if all := strings.Join(got, "\n"); (all != "") != tc.warns || tc.warns && !strings.Contains(all, `pool "tank"`) {
				t.Errorf("warnings %q, want one: %t", all, tc.warns)
			}
		})
	}
}

func TestDockerConfigPlan_validation(t *testing.T) {
	ctx := context.Background()
	p := newResourcePlanner(ctx, t, "truenas_docker_config")
	mirror := func(url string, insecure *tftypes.Value) map[string]tftypes.Value {
		m := map[string]tftypes.Value{"url": tfString(url)}
		if insecure != nil {
			m["insecure"] = *insecure
		}
		return m
	}
	unknown := func(name string) tftypes.Value {
		return tftypes.NewValue(p.typ.AttributeTypes[name], tftypes.UnknownValue)
	}
	unknownFlag := tftypes.NewValue(tftypes.Bool, tftypes.UnknownValue)
	pools := func(base string, size int64) tftypes.Value {
		list, _ := p.typ.AttributeTypes["address_pools"].(tftypes.List)
		return tftypes.NewValue(list, []tftypes.Value{
			tftypes.NewValue(list.ElementType, map[string]tftypes.Value{"base": tfString(base), "size": tfNumber(size)}),
		})
	}

	for name, tc := range map[string]struct {
		attribute string
		value     tftypes.Value
		want      string // part of the one error, empty for none
	}{
		"https":                    {"registry_mirrors", dockerMirrors(p, mirror("https://a.example.com", nil)), ""},
		"https, not verified":      {"registry_mirrors", dockerMirrors(p, mirror("https://a.example.com", set(tfBool(true)))), ""},
		"http":                     {"registry_mirrors", dockerMirrors(p, mirror("https://a.example.com", nil), mirror("http://b.example.com", nil)), "http://b.example.com uses plain HTTP"},
		"http, said to be secure":  {"registry_mirrors", dockerMirrors(p, mirror("http://b.example.com", set(tfBool(false)))), "needs insecure = true"},
		"http, insecure":           {"registry_mirrors", dockerMirrors(p, mirror("http://b.example.com", set(tfBool(true)))), ""},
		"http, insecure not known": {"registry_mirrors", dockerMirrors(p, mirror("http://b.example.com", &unknownFlag)), ""},
		"mirrors not known":        {"registry_mirrors", unknown("registry_mirrors"), ""},
		"no mirrors":               {"registry_mirrors", dockerMirrors(p), ""},
		"a host is not a URL":      {"registry_mirrors", dockerMirrors(p, mirror("mirror.example.com", nil)), "must start with http:// or https://"},
		"address range":            {"address_pools", pools("172.17.0.0/12", 24), ""},
		"not an address range":     {"address_pools", pools("docker/24", 24), "docker/24"},
		"no size":                  {"address_pools", pools("172.17.0.0/12", 0), "between 1 and 128"},
		"no ranges":                {"address_pools", tftypes.NewValue(p.typ.AttributeTypes["address_pools"], []tftypes.Value{}), "at least 1"},
		"an address":               {"address_pools", pools("172.17.0.1", 24), "must have a prefix length"},
		"an ipv6 address":          {"cidr_v6", tfString("fdd0::1"), "must have a prefix length"},
		"ipv6 network":             {"cidr_v6", tfString("fdd0::/64"), ""},
		"not an ipv6 network":      {"cidr_v6", tfString("fdd0/64"), "fdd0/64"},
		"no pool":                  {"pool", tfString(""), ""},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, err := tfprotov6.NewDynamicValue(p.typ, p.object(map[string]tftypes.Value{tc.attribute: tc.value}))
			if err != nil {
				t.Fatal(err)
			}
			resp, err := p.srv.ValidateResourceConfig(ctx, &tfprotov6.ValidateResourceConfigRequest{TypeName: p.name, Config: &cfg})
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == "" && len(resp.Diagnostics) == 0 {
				return
			}
			if tc.want == "" || len(resp.Diagnostics) != 1 || !strings.Contains(resp.Diagnostics[0].Detail, tc.want) {
				t.Errorf("want %q, got %d diagnostics", tc.want, len(resp.Diagnostics))
				for _, d := range resp.Diagnostics {
					t.Logf("%s: %s", d.Summary, d.Detail)
				}
			}
		})
	}
}
