package provider

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
)

var resourceBlockRE = regexp.MustCompile(`resource "(truenas_\w+)"`)

// importGapsThatReplace are arguments an import cannot fill in and that still
// replace the resource when they are set after it.
var importGapsThatReplace = map[string]string{
	"truenas_s3_access_key.secret": "a configured secret is meant to become the secret of the key, and only a new key can have it",
}

// TestImportGapsDoNotReplace looks at the arguments the import tests leave out
// because TrueNAS does not report them. An import leaves those null. With the
// framework's RequiresReplace or RequiresReplaceIfConfigured, the first apply
// after it would destroy what was imported. Use
// planmodifiers.RequiresReplaceIfChanged for them.
func TestImportGapsDoNotReplace(t *testing.T) {
	ctx := context.Background()
	schemas := map[string]schema.Schema{}
	for _, fn := range (&TrueNASProvider{}).Resources(ctx) {
		r := fn()
		meta, sch := &resource.MetadataResponse{}, &resource.SchemaResponse{}
		r.Metadata(ctx, resource.MetadataRequest{ProviderTypeName: "truenas"}, meta)
		r.Schema(ctx, resource.SchemaRequest{}, sch)
		schemas[meta.TypeName] = sch.Schema
	}

	used := map[string]bool{}
	for entry := range allowedIgnoreFields {
		file, field, _ := strings.Cut(entry, "::")
		for _, name := range resourcesIn(t, file) {
			attribute, ok := schemas[name].Attributes[field]
			if !ok || !replacesOnAnyChange(ctx, attribute) {
				continue
			}
			used[name+"."+field] = true
			if importGapsThatReplace[name+"."+field] == "" {
				t.Errorf("%s.%s is missing after an import (%s) and replaces: "+
					"applying a configuration that sets it destroys the imported resource", name, field, entry)
			}
		}
	}
	for name := range importGapsThatReplace {
		if !used[name] {
			t.Errorf("importGapsThatReplace still has %s, which no longer replaces", name)
		}
	}
}

// resourcesIn returns the resource types a test file configures.
func resourcesIn(t *testing.T, file string) []string {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("../resources", file))
	if os.IsNotExist(err) {
		src, err = os.ReadFile(file)
	}
	if err != nil {
		t.Fatalf("read %s: %v", file, err)
	}
	var names []string
	for _, m := range resourceBlockRE.FindAllStringSubmatch(string(src), -1) {
		names = append(names, m[1])
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// replacesOnAnyChange reports whether the attribute has a modifier of the
// framework that also replaces when the state had no value. They end their
// descriptions with the same words for every attribute type.
func replacesOnAnyChange(ctx context.Context, attribute schema.Attribute) bool {
	var modifiers []planmodifier.Describer
	switch a := attribute.(type) {
	case schema.StringAttribute:
		modifiers = describers(a.PlanModifiers)
	case schema.BoolAttribute:
		modifiers = describers(a.PlanModifiers)
	case schema.Int64Attribute:
		modifiers = describers(a.PlanModifiers)
	case schema.ListAttribute:
		modifiers = describers(a.PlanModifiers)
	case schema.SetAttribute:
		modifiers = describers(a.PlanModifiers)
	case schema.MapAttribute:
		modifiers = describers(a.PlanModifiers)
	case schema.SingleNestedAttribute:
		modifiers = describers(a.PlanModifiers)
	}
	return slices.ContainsFunc(modifiers, func(m planmodifier.Describer) bool {
		return strings.HasSuffix(m.Description(ctx), "Terraform will destroy and recreate the resource.")
	})
}

func describers[M planmodifier.Describer](modifiers []M) []planmodifier.Describer {
	out := make([]planmodifier.Describer, 0, len(modifiers))
	for _, m := range modifiers {
		out = append(out, m)
	}
	return out
}
