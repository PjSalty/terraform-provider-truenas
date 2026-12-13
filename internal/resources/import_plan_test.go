package resources_test

// What an import followed by an apply plans. TrueNAS does not report every
// argument a resource is created with, so the state of an imported resource
// has gaps. Those gaps must not make Terraform replace what it has adopted:
// for a pool that would destroy all data in it.

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func tfInt(n int64) tftypes.Value { return tftypes.NewValue(tftypes.Number, n) }

// replaced returns the arguments that make the plan replace the resource.
func replaced(resp *tfprotov6.PlanResourceChangeResponse) []string {
	var out []string
	for _, p := range resp.RequiresReplace {
		out = append(out, strings.TrimSuffix(strings.TrimPrefix(p.String(), `AttributeName("`), `")`))
	}
	slices.Sort(out)
	return out
}

func TestPoolPlan_replace(t *testing.T) {
	const (
		mirror = `{"data":[{"type":"MIRROR","disks":["sda","sdb"]}]}`
		raid   = `{"data":[{"type":"RAIDZ1","disks":["sda","sdb","sdc"]}]}`
	)
	// What an import and the read after it leave in state.
	imported := map[string]tftypes.Value{
		"id": tfString("1"), "name": tfString("tank"), "guid": tfString("42"), "path": tfString("/mnt/tank"),
		"status": tfString("ONLINE"), "healthy": tfBool(true), "encryption": tfBool(false),
		"deduplication": tfString(""), "checksum": tfString(""), "allow_duplicate_serials": tfBool(false),
	}
	created := maps.Clone(imported)
	created["topology_json"] = tfString(mirror)
	created["encryption_options_json"] = tfString(`{"passphrase":"a"}`)

	for _, tc := range []struct {
		name   string
		prior  map[string]tftypes.Value
		config map[string]tftypes.Value
		want   []string
		warns  string
		quiet  string
	}{
		{
			name: "imported, the documented example", prior: imported,
			config: map[string]tftypes.Value{"topology_json": tfString(mirror), "encryption": tfBool(false)},
			warns:  "uses topology_json only when it creates a pool", quiet: "DESTROY",
		},
		{
			name: "imported, every create argument", prior: imported,
			config: map[string]tftypes.Value{
				"topology_json": tfString(mirror), "encryption": tfBool(true), "force_topology": tfBool(true),
				"encryption_options_json": tfString(`{"passphrase":"a"}`), "checksum": tfString("SHA256"),
				"deduplication": tfString("ON"), "allow_duplicate_serials": tfBool(true),
			},
			warns: "uses topology_json, encryption, encryption_options_json, force_topology, deduplication, checksum, " +
				"allow_duplicate_serials only",
		},
		{name: "imported, only the name", prior: imported},
		{
			name: "imported, without a topology", prior: imported,
			config: map[string]tftypes.Value{"checksum": tfString("SHA256")},
			warns:  "uses checksum only", quiet: "topology_json",
		},
		{
			name: "created, another checksum", prior: created,
			config: map[string]tftypes.Value{
				"topology_json": tfString(mirror), "encryption_options_json": tfString(`{"passphrase":"a"}`), "checksum": tfString("ON"),
			},
			warns: "uses checksum only", quiet: "topology_json",
		},
		{
			name: "created, the same topology written differently", prior: created,
			config: map[string]tftypes.Value{
				"topology_json":           tfString(`{"data": [{"disks": ["sda", "sdb"], "type": "MIRROR"}]}`),
				"encryption_options_json": tfString(`{"passphrase": "a"}`),
			},
		},
		{
			name: "created, the arguments taken out", prior: created,
			config: map[string]tftypes.Value{"encryption_options_json": tftypes.NewValue(tftypes.String, nil)},
			warns:  "uses encryption_options_json only", quiet: "DESTROY",
		},
		{
			name: "created, another topology", prior: created,
			config: map[string]tftypes.Value{"topology_json": tfString(raid), "encryption_options_json": tfString(`{"passphrase":"a"}`)},
			want:   []string{"topology_json"}, warns: `DESTROY the pool "tank" and all data in it`,
		},
		{
			name: "created, other encryption options", prior: created,
			config: map[string]tftypes.Value{"topology_json": tfString(mirror), "encryption_options_json": tfString(`{"passphrase":"b"}`)},
			want:   []string{"encryption_options_json"}, warns: "DESTROY the pool",
		},
		{
			name: "imported, another name", prior: imported,
			config: map[string]tftypes.Value{"name": tfString("other")},
			want:   []string{"name"}, warns: "DESTROY the pool",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			config := map[string]tftypes.Value{"name": tfString("tank")}
			maps.Copy(config, tc.config)
			p := newResourcePlanner(ctx, t, "truenas_pool")
			// Terraform proposes the prior value where a computed argument is
			// not configured, and null where that has none.
			resp := p.respond(ctx, t, tc.prior, config, nil)
			if got := replaced(resp); !slices.Equal(got, tc.want) {
				t.Errorf("replaced by %v, want %v", got, tc.want)
			}
			// An update cannot find out an unknown topology.
			if len(tc.want) == 0 && !p.planned(t, resp)["topology_json"].IsKnown() {
				t.Error("topology_json is planned as unknown")
			}
			for _, d := range resp.Diagnostics {
				if d.Severity != tfprotov6.DiagnosticSeverityWarning {
					t.Errorf("unexpected error %s: %s", d.Summary, d.Detail)
				}
			}
			text := diagnosticText(resp.Diagnostics)
			switch {
			case tc.warns == "" && text != "":
				t.Errorf("unexpected warning: %s", text)
			case !strings.Contains(text, tc.warns):
				t.Errorf("warning does not contain %q: %s", tc.warns, text)
			case tc.quiet != "" && strings.Contains(text, tc.quiet):
				t.Errorf("warning contains %q: %s", tc.quiet, text)
			}
		})
	}
}

func TestCertificatePlan_afterImport(t *testing.T) {
	const cert = "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n"
	const csr = "-----BEGIN CERTIFICATE REQUEST-----\nMIIB\n-----END CERTIFICATE REQUEST-----"
	ctx := context.Background()
	p := newResourcePlanner(ctx, t, "truenas_certificate")
	mapping := func(id int64) tftypes.Value {
		return tftypes.NewValue(p.typ.AttributeTypes["dns_mapping"], map[string]tftypes.Value{"DNS:a.example.com": tfInt(id)})
	}
	state := func(createType string, over map[string]tftypes.Value) map[string]tftypes.Value {
		out := map[string]tftypes.Value{
			"id": tfString("1"), "name": tfString("web"), "create_type": tfString(createType),
			"certificate": tfString(cert), "key_type": tfString("RSA"),
		}
		maps.Copy(out, over)
		return out
	}
	config := func(createType string, over map[string]tftypes.Value) map[string]tftypes.Value {
		out := map[string]tftypes.Value{"name": tfString("web"), "create_type": tfString(createType)}
		maps.Copy(out, over)
		return out
	}
	acme := func(uri string, csrID int64, dns tftypes.Value) map[string]tftypes.Value {
		return map[string]tftypes.Value{"tos": tfBool(true), "csr_id": tfInt(csrID), "acme_directory_uri": tfString(uri), "dns_mapping": dns}
	}

	for _, tc := range []struct {
		name          string
		prior, config map[string]tftypes.Value
		want          []string
	}{
		{
			name:   "imported certificate with its key",
			prior:  state("CERTIFICATE_CREATE_IMPORTED", nil),
			config: config("CERTIFICATE_CREATE_IMPORTED", map[string]tftypes.Value{"certificate": tfString(cert), "privatekey": tfString("key")}),
		},
		{
			name:   "another key later",
			prior:  state("CERTIFICATE_CREATE_IMPORTED", map[string]tftypes.Value{"privatekey": tfString("key")}),
			config: config("CERTIFICATE_CREATE_IMPORTED", map[string]tftypes.Value{"certificate": tfString(cert), "privatekey": tfString("other")}),
			want:   []string{"privatekey"},
		},
		{
			name:   "imported ACME certificate",
			prior:  state("CERTIFICATE_CREATE_ACME", nil),
			config: config("CERTIFICATE_CREATE_ACME", acme("https://a.example/dir", 2, mapping(1))),
		},
		{
			name:   "other ACME arguments later",
			prior:  state("CERTIFICATE_CREATE_ACME", acme("https://a.example/dir", 2, mapping(1))),
			config: config("CERTIFICATE_CREATE_ACME", acme("https://b.example/dir", 3, mapping(4))),
			want:   []string{"acme_directory_uri", "csr_id", "dns_mapping"},
		},
		{
			name:   "imported signing request that was brought along",
			prior:  state("CERTIFICATE_CREATE_CSR", map[string]tftypes.Value{"csr": tfString(csr)}),
			config: config("CERTIFICATE_CREATE_IMPORTED_CSR", map[string]tftypes.Value{"csr": tfString(csr + "\n"), "privatekey": tfString("key")}),
		},
		{
			name:   "another signing request",
			prior:  state("CERTIFICATE_CREATE_CSR", map[string]tftypes.Value{"csr": tfString(csr)}),
			config: config("CERTIFICATE_CREATE_IMPORTED_CSR", map[string]tftypes.Value{"csr": tfString("other"), "privatekey": tfString("key")}),
			want:   []string{"csr"},
		},
		{
			name:   "another create_type",
			prior:  state("CERTIFICATE_CREATE_IMPORTED", nil),
			config: config("CERTIFICATE_CREATE_ACME", acme("https://a.example/dir", 2, mapping(1))),
			want:   []string{"create_type"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := p.respond(ctx, t, tc.prior, tc.config, nil)
			if text := diagnosticText(resp.Diagnostics); text != "" {
				t.Errorf("unexpected diagnostic: %s", text)
			}
			if got := replaced(resp); !slices.Equal(got, tc.want) {
				t.Errorf("replaced by %v, want %v", got, tc.want)
			}
		})
	}
}

func TestContainerPlan_afterImport(t *testing.T) {
	ctx := context.Background()
	p := newResourcePlanner(ctx, t, "truenas_container")
	image := func(version string) tftypes.Value {
		return tftypes.NewValue(p.typ.AttributeTypes["image"], map[string]tftypes.Value{"name": tfString("debian"), "version": tfString(version)})
	}
	for _, tc := range []struct {
		name            string
		stateImage      tftypes.Value
		statePool, pool string
		want            []string
	}{
		{name: "imported", statePool: "tank", pool: "tank"},
		{name: "imported, the preferred pool", statePool: "tank", pool: ""},
		{name: "unchanged", stateImage: image("13"), statePool: "tank", pool: "tank"},
		{name: "another image", stateImage: image("12"), statePool: "tank", pool: "tank", want: []string{"image"}},
		{name: "another pool", stateImage: image("13"), statePool: "tank", pool: "fast", want: []string{"pool"}},
		{name: "the preferred pool by name", stateImage: image("13"), statePool: "", pool: "tank"},
		{name: "another pool than the preferred one", stateImage: image("13"), statePool: "", pool: "fast", want: []string{"pool"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prior := map[string]tftypes.Value{"id": tfString("1"), "name": tfString("web"), "pool": tfString(tc.statePool),
				"dataset": tfString("tank/.truenas_containers/containers/web")}
			if tc.stateImage.Type() != nil {
				prior["image"] = tc.stateImage
			}
			config := map[string]tftypes.Value{"name": tfString("web"), "image": image("13"), "pool": tfString(tc.pool)}
			if got := replaced(p.respond(ctx, t, prior, config, nil)); !slices.Equal(got, tc.want) {
				t.Errorf("replaced by %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAppPlan_afterImport(t *testing.T) {
	const human = "2.0.5_1.1.23"
	null := tftypes.NewValue(tftypes.String, nil)
	for _, tc := range []struct {
		name          string
		prior, config map[string]tftypes.Value
		want          []string
	}{
		{name: "the installed version", config: map[string]tftypes.Value{"version": tfString("1.1.23")}},
		{
			name:   "app and catalog version the same",
			prior:  map[string]tftypes.Value{"human_version": tfString("1.1.23")},
			config: map[string]tftypes.Value{"version": tfString("1.1.23")},
		},
		{name: "another version", config: map[string]tftypes.Value{"version": tfString("1.1.22")}, want: []string{"version"}},
		{name: "the end of the installed version", config: map[string]tftypes.Value{"version": tfString("1.23")}, want: []string{"version"}},
		{
			name:   "another version than the pinned one",
			prior:  map[string]tftypes.Value{"version": tfString("1.1.22")},
			config: map[string]tftypes.Value{"version": tfString("1.1.23")}, want: []string{"version"},
		},
		{name: "no train", config: map[string]tftypes.Value{"train": null}},
		{name: "no train, other values", config: map[string]tftypes.Value{"train": null, "values": tfString(`{"a":1}`)}},
		{name: "another train", config: map[string]tftypes.Value{"train": tfString("stable")}, want: []string{"train"}},
		{name: "another app", config: map[string]tftypes.Value{"catalog_app": tfString("jellyfin")}, want: []string{"catalog_app"}},
		{
			name:  "a source TrueNAS does not report",
			prior: map[string]tftypes.Value{"catalog_app": tfString("")},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			p := newResourcePlanner(ctx, t, "truenas_app")
			prior := map[string]tftypes.Value{
				"id": tfString("plex"), "app_name": tfString("plex"), "catalog_app": tfString("plex"), "train": tfString("community"),
				"version": tfString("latest"), "human_version": tfString(human), "values": tfString("{}"),
			}
			maps.Copy(prior, tc.prior)
			config := map[string]tftypes.Value{"app_name": tfString("plex"), "catalog_app": tfString("plex"), "train": tfString("community")}
			maps.Copy(config, tc.config)
			// Terraform proposes the prior value where a computed argument
			// is not configured.
			proposed := map[string]tftypes.Value{}
			if config["train"].IsNull() {
				proposed["train"] = prior["train"]
			}
			if got := replaced(p.respond(ctx, t, prior, config, proposed)); !slices.Equal(got, tc.want) {
				t.Errorf("replaced by %v, want %v", got, tc.want)
			}
		})
	}
}
