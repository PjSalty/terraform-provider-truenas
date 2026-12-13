package provider

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PjSalty/terraform-provider-truenas/internal/planhelpers"
)

// TestResourcesHaveTimeoutsBlock verifies that every resource schema
// declares a `timeouts` block. The Plugin Framework ships a first-class
// timeouts helper (github.com/hashicorp/terraform-plugin-framework-timeouts)
// that plugs directly into the schema.Block map; the established convention
// is that every resource uses it so operators can override the default
// CRUD deadlines per-resource in HCL:
//
//	resource "truenas_dataset" "slow_prod" {
//	  pool = "tank"
//	  name = "bulk"
//	  timeouts {
//	    create = "30m"
//	    read   = "5m"
//	    update = "10m"
//	    delete = "30m"
//	  }
//	}
//
// Without this block, a slow prod endpoint (e.g. pool scrub status on a
// 300TB array) will be capped at the provider-level default and operators
// have no way to raise it for the one resource they need.
//
// Currently 62/62 resources pass this check. The test exists to
// guard against a drive-by refactor silently dropping the block.
func TestResourcesHaveTimeoutsBlock(t *testing.T) {
	matches, err := filepath.Glob("../resources/*.go")
	if err != nil {
		t.Fatalf("glob resources: %v", err)
	}
	var missing []string
	for _, m := range matches {
		base := filepath.Base(m)
		if strings.HasSuffix(base, "_test.go") {
			continue
		}
		src, err := os.ReadFile(m)
		if err != nil {
			t.Fatalf("read %s: %v", m, err)
		}
		text := string(src)
		// Every resource file that declares a Schema must contain at
		// least one reference to the plugin-framework-timeouts package.
		// Allow either the Block() helper (most common) or the
		// Attributes() helper (used on a few resource schemas that
		// prefer flat attributes over nested blocks).
		if !strings.Contains(text, "timeouts.Block(") &&
			!strings.Contains(text, "timeouts.Attributes(") {
			missing = append(missing, base)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("the following resources do not declare a timeouts block/attribute, "+
			"operators have no way to override CRUD deadlines per-resource:\n%s\n\n"+
			"Fix by adding a timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, "+
			"Update: true, Delete: true}) entry to the resource's schema.Blocks map. "+
			"See internal/resources/dataset.go:69 for the reference pattern.",
			strings.Join(missing, "\n  "))
	}
}

// TestResourcesConsumeTimeoutsBlock is the enforcement half of
// TestResourcesHaveTimeoutsBlock above.
//
// That test checks a resource DECLARES a timeouts block. All 68 did, and not
// one of them read it: a practitioner could write `timeouts { create = "45m" }`
// and change nothing at all, because no CRUD method ever derived a context
// from the value. Presence checked, enforcement not, which is the failure mode
// this repo's own principles name and the reason GitHub #34 exists.
//
// A CRUD method is exempt only when it makes no API call, so there is nothing
// to bound. Those are listed with a reason.
func TestResourcesConsumeTimeoutsBlock(t *testing.T) {
	t.Parallel()

	// method key is "<file>::<Method>". A no-op has no call to bound.
	exempt := map[string]string{
		"disk.go::Delete":               "state-only removal, makes no API call",
		"docker_config.go::Delete":      "no-op, singleton config is not removable",
		"lxc_config.go::Delete":         "no-op, singleton config is not removable",
		"iscsi_global.go::Delete":       "no-op, singleton config is not removable",
		"replication_config.go::Delete": "no-op, singleton config is not removable",
		"s3_config.go::Delete":          "no-op, singleton config is not removable",
		"resilver_config.go::Delete":    "no-op, singleton config is not removable",
		"system_advanced.go::Delete":    "no-op, singleton config is not removable",
		"nvmet_global.go::Delete":       "state-only removal, makes no API call",
		"system_update.go::Delete":      "no-op, singleton config is not removable",
		"service.go::Delete":            "state-only removal, makes no API call",
	}

	root, err := findRepoRoot()
	if err != nil {
		t.Fatalf("finding repo root: %v", err)
	}
	files, err := filepath.Glob(filepath.Join(root, "internal", "resources", "*.go"))
	if err != nil {
		t.Fatalf("globbing resources: %v", err)
	}

	var missing []string
	checked := 0
	for _, f := range files {
		base := filepath.Base(f)
		if strings.HasSuffix(base, "_test.go") {
			continue
		}
		data, readErr := os.ReadFile(f)
		if readErr != nil {
			t.Fatalf("read %s: %v", f, readErr)
		}
		src := string(data)
		if !strings.Contains(src, "timeouts.Block(") && !strings.Contains(src, "timeouts.Attributes(") {
			continue
		}
		for _, m := range crudMethodInvariantRE.FindAllStringSubmatchIndex(src, -1) {
			method := src[m[2]:m[3]]
			key := base + "::" + method
			if _, ok := exempt[key]; ok {
				continue
			}
			body := methodBodyAfter(src, m[0])
			checked++
			if !strings.Contains(body, "planhelpers.With"+method+"Timeout(") {
				missing = append(missing, key)
			}
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("%d CRUD method(s) declare a timeouts block and never read it:\n  %s\n\n"+
			"Derive the context from it, e.g.\n"+
			"  ctx, cancel := planhelpers.WithCreateTimeout(ctx, plan.Timeouts, &resp.Diagnostics)\n"+
			"  defer cancel()\n"+
			"A method that makes no API call has nothing to bound; add it to exempt with a reason.",
			len(missing), strings.Join(missing, "\n  "))
	}
	if checked == 0 {
		t.Fatal("no CRUD methods were checked; the walk is broken, not the resources")
	}
	t.Logf("checked %d CRUD methods, %d exempt", checked, len(exempt))
}

// TestDocumentedTimeoutDefaultsMatchCode keeps the three places that talk
// about CRUD deadlines telling the same story.
//
// planhelpers is the only place a default is applied. The registry page for
// every resource states that default next to each operation the schema
// declares, and no schema description quotes a number of its own. When the
// timeouts block was decorative (GitHub #34) the pages said 10m, six
// descriptions promised 20m to 60m, and the helper enforced 20m once it
// existed; nothing checked any of it. This does.
func TestDocumentedTimeoutDefaultsMatchCode(t *testing.T) {
	t.Parallel()

	minutes := func(d time.Duration) string { return strconv.Itoa(int(d.Minutes())) + "m" }
	want := map[string]struct{ verb, def string }{
		"Create": {"creating", minutes(planhelpers.DefaultCreateTimeout)},
		"Read":   {"reading", minutes(planhelpers.DefaultReadTimeout)},
		"Update": {"updating", minutes(planhelpers.DefaultUpdateTimeout)},
		"Delete": {"deleting", minutes(planhelpers.DefaultDeleteTimeout)},
	}
	optsRE := regexp.MustCompile(`timeouts\.Opts\{([^}]*)\}`)
	typeRE := regexp.MustCompile(`ProviderTypeName \+ "(_[a-z0-9_]+)"`)

	files, err := filepath.Glob("../resources/*.go")
	if err != nil {
		t.Fatalf("glob resources: %v", err)
	}
	var problems []string
	checked := 0
	for _, f := range files {
		base := filepath.Base(f)
		if strings.HasSuffix(base, "_test.go") {
			continue
		}
		data, readErr := os.ReadFile(f)
		if readErr != nil {
			t.Fatalf("read %s: %v", f, readErr)
		}
		src := string(data)
		if strings.Contains(src, "Default timeouts:") {
			problems = append(problems, base+": schema description quotes its own timeout defaults; planhelpers is the only source")
		}
		opts := optsRE.FindStringSubmatch(src)
		typ := typeRE.FindStringSubmatch(src)
		if opts == nil || typ == nil {
			continue
		}
		doc := filepath.Join("..", "..", "docs", "resources", strings.TrimPrefix(typ[1], "_")+".md")
		page, docErr := os.ReadFile(doc)
		if docErr != nil {
			problems = append(problems, base+": "+docErr.Error())
			continue
		}
		checked++
		for _, op := range []string{"Create", "Read", "Update", "Delete"} {
			if !strings.Contains(opts[1], op+": true") {
				continue
			}
			line := "* `" + strings.ToLower(op) + "` - (Default `" + want[op].def + "`) Timeout for " + want[op].verb + " the resource."
			if !strings.Contains(string(page), line) {
				problems = append(problems, filepath.Base(doc)+": missing "+line)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no resource declared a timeouts block, the check ran against nothing")
	}
	if len(problems) > 0 {
		t.Fatalf("documented timeout defaults disagree with planhelpers (%d resources checked):\n  %s",
			checked, strings.Join(problems, "\n  "))
	}
}
