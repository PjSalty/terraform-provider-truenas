package resources_test

// Plan-level tests for truenas_ntp_server and truenas_system_security, on the
// planner of replication_plan_test.go.

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func TestNTPServerPlan_defaults(t *testing.T) {
	ctx := context.Background()
	p := newResourcePlanner(ctx, t, "truenas_ntp_server")
	planned := p.plan(ctx, t, nil, map[string]tftypes.Value{"address": tfString("ntp.example.com")}, nil)
	for name, want := range map[string]tftypes.Value{
		"burst": tfBool(false), "iburst": tfBool(true), "prefer": tfBool(false), "minpoll": tfNumber(6),
		"maxpoll": tfNumber(10), "nts": tfBool(false), "force": tfBool(false),
	} {
		if !planned[name].Equal(want) {
			t.Errorf("%s is planned as %s, want %s", name, planned[name], want)
		}
	}
}

func TestNTPServerPlan_pollInterval(t *testing.T) {
	ctx := context.Background()
	p := newResourcePlanner(ctx, t, "truenas_ntp_server")
	unknown := tftypes.NewValue(tftypes.Number, tftypes.UnknownValue)

	for name, tc := range map[string]struct {
		config map[string]*tftypes.Value
		want   string // part of the error, empty for none
	}{
		"defaults":                       {nil, ""},
		"equal":                          {map[string]*tftypes.Value{"minpoll": set(tfNumber(8)), "maxpoll": set(tfNumber(8))}, "maxpoll (8) must be higher than minpoll (8)"},
		"minpoll over the default":       {map[string]*tftypes.Value{"minpoll": set(tfNumber(12))}, "maxpoll (10) must be higher than minpoll (12)"},
		"maxpoll not known yet":          {map[string]*tftypes.Value{"minpoll": set(tfNumber(12)), "maxpoll": &unknown}, ""},
		"minpoll not known yet":          {map[string]*tftypes.Value{"minpoll": &unknown, "maxpoll": set(tfNumber(0))}, ""},
		"long interval without nts":      {map[string]*tftypes.Value{"maxpoll": set(tfNumber(22))}, ""},
		"longest interval with nts":      {map[string]*tftypes.Value{"maxpoll": set(tfNumber(21)), "nts": set(tfBool(true))}, ""},
		"longer than the limit with nts": {map[string]*tftypes.Value{"maxpoll": set(tfNumber(22)), "nts": set(tfBool(true))}, "at most 21"},
	} {
		t.Run(name, func(t *testing.T) {
			resp := p.respond(ctx, t, nil, with(map[string]tftypes.Value{"address": tfString("ntp.example.com")}, tc.config), nil)
			var got []string
			for _, d := range resp.Diagnostics {
				got = append(got, d.Detail)
			}
			if all := strings.Join(got, "\n"); (tc.want == "") != (all == "") || !strings.Contains(all, tc.want) {
				t.Errorf("diagnostics %q, want %q", all, tc.want)
			}
		})
	}
}

// Turning STIG mode on makes TrueNAS set every password rule that has no value.
// Only a plan that does so may leave them open, and only those.
func TestSystemSecurityPlan_stigSetsMissingRules(t *testing.T) {
	ctx := context.Background()
	p := newResourcePlanner(ctx, t, "truenas_system_security")
	noRules := tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, []tftypes.Value{})
	state := map[string]tftypes.Value{
		"id": tfString("system_security"), "enable_fips": tfBool(true), "enable_gpos_stig": tfBool(false), "require_nts": tfBool(true),
		"min_password_age": tfNumber(0), "max_password_age": tfNumber(0), "min_password_length": tfNumber(16),
		"password_complexity_ruleset": noRules, "password_history_length": tfNumber(0),
	}
	stigOn := with(state, map[string]*tftypes.Value{"enable_gpos_stig": set(tfBool(true))})

	for name, tc := range map[string]struct {
		state, config map[string]tftypes.Value
		open          []string
	}{
		"turning it on": {state, map[string]tftypes.Value{"enable_gpos_stig": tfBool(true)},
			[]string{"min_password_age", "max_password_age", "password_complexity_ruleset", "password_history_length"}},
		"turning it on with rules": {state, map[string]tftypes.Value{
			"enable_gpos_stig": tfBool(true), "max_password_age": tfNumber(30), "password_complexity_ruleset": noRules,
			"password_history_length": tfNumber(0)},
			[]string{"min_password_age"}},
		"already on":        {stigOn, map[string]tftypes.Value{"enable_gpos_stig": tfBool(true), "require_nts": tfBool(false)}, nil},
		"another change":    {state, map[string]tftypes.Value{"require_nts": tfBool(false)}, nil},
		"no change at all":  {state, map[string]tftypes.Value{"require_nts": tfBool(true)}, nil},
		"nothing is listed": {state, nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			planned := p.plan(ctx, t, tc.state, tc.config, nil)
			for attribute, want := range tc.state {
				if configured, ok := tc.config[attribute]; ok {
					want = configured
				}
				switch open := slices.Contains(tc.open, attribute); {
				case open && planned[attribute].IsKnown():
					t.Errorf("%s is planned as %s, want unknown", attribute, planned[attribute])
				case !open && !planned[attribute].Equal(want):
					t.Errorf("%s is planned as %s, want %s", attribute, planned[attribute], want)
				}
			}
		})
	}

	// On a create, and on a destroy, there is nothing to leave open.
	if planned := p.plan(ctx, t, nil, map[string]tftypes.Value{"require_nts": tfBool(true)}, nil); planned["enable_fips"].IsKnown() {
		t.Errorf("a create promises enable_fips = %s", planned["enable_fips"])
	}
}

// STIG mode with a rule switched off would fail only after STIG mode is on.
func TestSystemSecurityPlan_stigNeedsEveryRule(t *testing.T) {
	ctx := context.Background()
	p := newResourcePlanner(ctx, t, "truenas_system_security")
	off := map[string]tftypes.Value{
		"min_password_age": tfNumber(0), "max_password_age": tfNumber(0), "min_password_length": tfNumber(0), "password_history_length": tfNumber(0),
		"password_complexity_ruleset": tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, []tftypes.Value{}),
	}
	unknown := map[string]tftypes.Value{}
	for name, v := range off {
		unknown[name] = tftypes.NewValue(v.Type(), tftypes.UnknownValue)
	}
	for name, tc := range map[string]struct {
		stig  tftypes.Value
		rules map[string]tftypes.Value
		want  int
	}{
		"stig with rules off":         {tfBool(true), off, len(off)},
		"stig, rules not known yet":   {tfBool(true), unknown, 0},
		"stig without rules":          {tfBool(true), nil, 0},
		"no stig":                     {tfBool(false), off, 0},
		"stig not known yet":          {tftypes.NewValue(tftypes.Bool, tftypes.UnknownValue), off, 0},
		"stig with a rule of its own": {tfBool(true), map[string]tftypes.Value{"min_password_length": tfNumber(16)}, 0},
		"stig with one rule off":      {tfBool(true), map[string]tftypes.Value{"max_password_age": tfNumber(0)}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			config := map[string]tftypes.Value{"enable_gpos_stig": tc.stig}
			maps.Copy(config, tc.rules)
			cfg, err := tfprotov6.NewDynamicValue(p.typ, p.object(config))
			if err != nil {
				t.Fatal(err)
			}
			resp, err := p.srv.ValidateResourceConfig(ctx, &tfprotov6.ValidateResourceConfigRequest{TypeName: p.name, Config: &cfg})
			if err != nil {
				t.Fatal(err)
			}
			for _, d := range resp.Diagnostics {
				if d.Summary != "Invalid Password Rule" {
					t.Errorf("unexpected diagnostic %s: %s", d.Summary, d.Detail)
				}
			}
			if len(resp.Diagnostics) != tc.want {
				t.Errorf("%d diagnostics, want %d", len(resp.Diagnostics), tc.want)
			}
		})
	}
}
