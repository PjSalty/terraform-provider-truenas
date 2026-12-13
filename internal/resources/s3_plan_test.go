package resources_test

// Plan-level tests for the S3 resources, on the planner of
// replication_plan_test.go. What these plans hold is decided by defaults,
// plan modifiers and ModifyPlan together, so they run through the provider.

import (
	"context"
	"maps"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func tfNumber(n int64) tftypes.Value { return tftypes.NewValue(tftypes.Number, n) }

// with returns a copy of base with the given changes. A nil value removes
// the attribute.
func with(base map[string]tftypes.Value, changes map[string]*tftypes.Value) map[string]tftypes.Value {
	out := maps.Clone(base)
	for name, v := range changes {
		if v == nil {
			delete(out, name)
			continue
		}
		out[name] = *v
	}
	return out
}

func set(v tftypes.Value) *tftypes.Value { return &v }

// s3BucketState is a bucket as it is in state after a create.
func s3BucketState(p resourcePlanner) map[string]tftypes.Value {
	strs := tftypes.Set{ElementType: tftypes.String}
	return map[string]tftypes.Value{
		"id": tfString("7"), "name": tfString("photos"), "owner": tfString("svc"), "enabled": tfBool(true),
		"dataset": tfString("tank/photos"), "layout": tfString("BUCKET"),
		"grants":            tftypes.NewValue(p.typ.AttributeTypes["grants"], []tftypes.Value{}),
		"permissions_model": tfString("S3"), "object_ownership": tfString("BUCKET_OWNER_ENFORCED"),
		"versioning": tfString("OFF"), "snapshot_versions": tftypes.NewValue(strs, []tftypes.Value{}),
		"snapshot_versions_max": tfNumber(64), "multipart_etag": tfString("MINTED"), "object_lock": tfBool(false),
	}
}

func (p resourcePlanner) everyoneReads() tftypes.Value {
	typ, _ := p.typ.AttributeTypes["grants"].(tftypes.Set)
	return tftypes.NewValue(typ, []tftypes.Value{tftypes.NewValue(typ.ElementType, map[string]tftypes.Value{
		"principal_type": tfString("EVERYONE"), "xid": tftypes.NewValue(tftypes.Number, nil), "access": tfString("READONLY"),
	})})
}

var s3BucketConfig = map[string]tftypes.Value{"name": tfString("photos"), "owner": tfString("svc")}

func TestS3BucketPlan_createLeavesDefaultsToTheServer(t *testing.T) {
	ctx := context.Background()
	p := newResourcePlanner(ctx, t, "truenas_s3_bucket")
	planned := p.plan(ctx, t, nil, s3BucketConfig, nil)

	// The server picks these: some depend on the layout or on the license.
	for _, name := range []string{
		"id", "dataset", "permissions_model", "object_ownership", "versioning",
		"snapshot_versions", "snapshot_versions_max", "multipart_etag", "object_lock",
	} {
		if planned[name].IsKnown() {
			t.Errorf("%s is planned as %s, want unknown", name, planned[name])
		}
	}
	for _, name := range []string{"object_lock_default_mode", "object_lock_default_days", "audit", "audit_overflow"} {
		if !planned[name].IsNull() {
			t.Errorf("%s is planned as %s, want null", name, planned[name])
		}
	}
	if !planned["layout"].Equal(tfString("BUCKET")) || !planned["enabled"].Equal(tfBool(true)) {
		t.Errorf("layout = %s, enabled = %s", planned["layout"], planned["enabled"])
	}
}

func TestS3BucketPlan_unchangedConfigurationChangesNothing(t *testing.T) {
	ctx := context.Background()
	p := newResourcePlanner(ctx, t, "truenas_s3_bucket")
	prior := s3BucketState(p)
	planned := p.plan(ctx, t, prior, s3BucketConfig, nil)
	for name, want := range prior {
		if !planned[name].Equal(want) {
			t.Errorf("%s is planned as %s, want %s", name, planned[name], want)
		}
	}
}

// A grant that is not in the configuration is access nobody asked for, so
// leaving the argument out removes it.
func TestS3BucketPlan_omittedGrantsAreRemoved(t *testing.T) {
	ctx := context.Background()
	p := newResourcePlanner(ctx, t, "truenas_s3_bucket")
	prior := with(s3BucketState(p), map[string]*tftypes.Value{"grants": set(p.everyoneReads())})
	planned := p.plan(ctx, t, prior, s3BucketConfig, nil)

	var grants []tftypes.Value
	if err := planned["grants"].As(&grants); err != nil || len(grants) != 0 {
		t.Errorf("grants are planned as %s (%v), want none", planned["grants"], err)
	}
}

func replacedAttributes(resp *tfprotov6.PlanResourceChangeResponse) string {
	names := make([]string, 0, len(resp.RequiresReplace))
	for _, path := range resp.RequiresReplace {
		names = append(names, path.String())
	}
	return strings.Join(names, " ")
}

func diagnosticText(diags []*tfprotov6.Diagnostic) string {
	var b strings.Builder
	for _, d := range diags {
		b.WriteString(d.Attribute.String() + " " + d.Summary + ": " + d.Detail + "\n")
	}
	return b.String()
}

// The server decides the object ownership of a MULTIPROTOCOL bucket, and
// wants to be told when a bucket stops being one.
func TestS3BucketPlan_permissionsModelSettlesOwnership(t *testing.T) {
	ctx := context.Background()
	p := newResourcePlanner(ctx, t, "truenas_s3_bucket")
	multiprotocol := map[string]*tftypes.Value{
		"permissions_model": set(tfString("MULTIPROTOCOL")), "object_ownership": set(tfString("OBJECT_WRITER")),
	}

	t.Run("to MULTIPROTOCOL", func(t *testing.T) {
		cfg := with(s3BucketConfig, map[string]*tftypes.Value{"permissions_model": set(tfString("MULTIPROTOCOL"))})
		planned := p.plan(ctx, t, s3BucketState(p), cfg, nil)
		if !planned["object_ownership"].Equal(tfString("OBJECT_WRITER")) {
			t.Errorf("object_ownership is planned as %s, want what TrueNAS sets", planned["object_ownership"])
		}
	})

	t.Run("to S3 without an ownership", func(t *testing.T) {
		cfg := with(s3BucketConfig, map[string]*tftypes.Value{"permissions_model": set(tfString("S3"))})
		resp := p.respond(ctx, t, with(s3BucketState(p), multiprotocol), cfg, nil)
		if text := diagnosticText(resp.Diagnostics); !strings.Contains(text, "Missing Object Ownership") {
			t.Errorf("diagnostics = %q", text)
		}
	})

	t.Run("to S3 with an ownership", func(t *testing.T) {
		cfg := with(s3BucketConfig, map[string]*tftypes.Value{
			"permissions_model": set(tfString("S3")), "object_ownership": set(tfString("BUCKET_OWNER_ENFORCED")),
		})
		planned := p.plan(ctx, t, with(s3BucketState(p), multiprotocol), cfg, nil)
		if !planned["object_ownership"].Equal(tfString("BUCKET_OWNER_ENFORCED")) {
			t.Errorf("object_ownership is planned as %s", planned["object_ownership"])
		}
	})

	t.Run("to S3 with another layout", func(t *testing.T) {
		prior := with(s3BucketState(p), multiprotocol)
		prior["layout"] = tfString("DATASET")
		cfg := with(s3BucketConfig, map[string]*tftypes.Value{"permissions_model": set(tfString("S3"))})
		resp := p.respond(ctx, t, prior, cfg, nil)
		if len(resp.Diagnostics) != 0 || !strings.Contains(replacedAttributes(resp), "layout") {
			t.Errorf("replaced = %q, diagnostics = %q, want only a replacement",
				replacedAttributes(resp), diagnosticText(resp.Diagnostics))
		}
	})
}

func TestS3AccessKeyPlan_secret(t *testing.T) {
	ctx := context.Background()
	p := newResourcePlanner(ctx, t, "truenas_s3_access_key")
	state := map[string]tftypes.Value{
		"id": tfString("4"), "name": tfString("backup"), "username": tfString("svc"), "enabled": tfBool(true),
		"access_key": tfString("AKIAEXAMPLE00000"), "secret": tfString("generated-secret"),
		"manage_buckets": tfBool(false), "status": tfString("ENABLED"),
	}
	cfg := map[string]tftypes.Value{"name": tfString("renamed"), "username": tfString("svc")}

	t.Run("generated", func(t *testing.T) {
		planned := p.plan(ctx, t, state, cfg, nil)
		if !planned["secret"].Equal(state["secret"]) || !planned["access_key"].Equal(state["access_key"]) {
			t.Errorf("a rename plans secret %s and access_key %s", planned["secret"], planned["access_key"])
		}
	})

	// The secret of an imported key is not known. That must not replace it.
	t.Run("imported", func(t *testing.T) {
		resp := p.respond(ctx, t, with(state, map[string]*tftypes.Value{"secret": nil}), cfg, nil)
		if len(resp.Diagnostics) != 0 || len(resp.RequiresReplace) != 0 {
			t.Errorf("a rename replaces over %q (%s)", replacedAttributes(resp), diagnosticText(resp.Diagnostics))
		}
	})

	t.Run("changed", func(t *testing.T) {
		resp := p.respond(ctx, t, state, with(cfg, map[string]*tftypes.Value{"secret": set(tfString("another-secret-value"))}), nil)
		if !strings.Contains(replacedAttributes(resp), "secret") {
			t.Errorf("replaced = %q, want secret", replacedAttributes(resp))
		}
	})
}

func TestS3ValidateConfig(t *testing.T) {
	ctx := context.Background()
	unknown := tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
	key := map[string]tftypes.Value{"name": tfString("backup"), "username": tfString("svc")}

	for name, tc := range map[string]struct {
		resource string
		base     map[string]tftypes.Value
		changes  map[string]*tftypes.Value
		want     string // part of the error, empty for a valid configuration
	}{
		"bucket": {"truenas_s3_bucket", s3BucketConfig, nil, ""},
		"DATASET without a dataset": {
			"truenas_s3_bucket", s3BucketConfig,
			map[string]*tftypes.Value{"layout": set(tfString("DATASET"))}, "dataset is required",
		},
		"DATASET with a dataset not known yet": {
			"truenas_s3_bucket", s3BucketConfig,
			map[string]*tftypes.Value{"layout": set(tfString("DATASET")), "dataset": set(unknown)}, "",
		},
		"MULTIPROTOCOL with an ownership it cannot have": {
			"truenas_s3_bucket", s3BucketConfig,
			map[string]*tftypes.Value{
				"permissions_model": set(tfString("MULTIPROTOCOL")), "object_ownership": set(tfString("BUCKET_OWNER_ENFORCED")),
			}, "always has the object ownership",
		},
		"DATASET defaults to MULTIPROTOCOL": {
			"truenas_s3_bucket", s3BucketConfig,
			map[string]*tftypes.Value{
				"layout": set(tfString("DATASET")), "dataset": set(tfString("tank/files")),
				"object_ownership": set(tfString("BUCKET_OWNER_PREFERRED")),
			}, "always has the object ownership",
		},
		"MULTIPROTOCOL with the ownership it has": {
			"truenas_s3_bucket", s3BucketConfig,
			map[string]*tftypes.Value{
				"permissions_model": set(tfString("MULTIPROTOCOL")), "object_ownership": set(tfString("OBJECT_WRITER")),
			}, "",
		},
		"a lock mode without days": {
			"truenas_s3_bucket", s3BucketConfig,
			map[string]*tftypes.Value{"object_lock_default_mode": set(tfString("GOVERNANCE"))}, "object_lock_default_days",
		},
		"key":                 {"truenas_s3_access_key", key, nil, ""},
		"key with an expiry":  {"truenas_s3_access_key", key, map[string]*tftypes.Value{"expires_at": set(tfString("2030-01-31T00:00:00Z"))}, ""},
		"key with a bad time": {"truenas_s3_access_key", key, map[string]*tftypes.Value{"expires_at": set(tfString("2030-01-31"))}, "RFC 3339"},
		"key with a short ID": {"truenas_s3_access_key", key, map[string]*tftypes.Value{"access_key": set(tfString("SHORT"))}, "16 to 128"},
	} {
		t.Run(name, func(t *testing.T) {
			p := newResourcePlanner(ctx, t, tc.resource)
			cfg, err := tfprotov6.NewDynamicValue(p.typ, p.object(with(tc.base, tc.changes)))
			if err != nil {
				t.Fatal(err)
			}
			resp, err := p.srv.ValidateResourceConfig(ctx, &tfprotov6.ValidateResourceConfigRequest{TypeName: p.name, Config: &cfg})
			if err != nil {
				t.Fatal(err)
			}
			text := diagnosticText(resp.Diagnostics)
			if (tc.want == "") != (text == "") || !strings.Contains(text, tc.want) {
				t.Errorf("diagnostics = %q, want %q", text, tc.want)
			}
		})
	}
}
