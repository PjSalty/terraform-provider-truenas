package provider

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// TestGuideTemplatesMatchDocs compares the two copies of every guide.
// `tfplugindocs generate` deletes docs/guides and writes it again from
// templates/guides, so a change to one copy is lost. The templates have no
// template directives, which makes the pairs identical byte for byte.
func TestGuideTemplatesMatchDocs(t *testing.T) {
	const templates, docs = "../../templates/guides", "../../docs/guides"
	for _, dirs := range [][2]string{{templates, docs}, {docs, templates}} {
		pages, err := filepath.Glob(filepath.Join(dirs[0], "*.md"))
		if err != nil || len(pages) == 0 {
			t.Fatalf("%d guides in %s: %v", len(pages), dirs[0], err)
		}
		for _, page := range pages {
			a, err := os.ReadFile(page)
			if err != nil {
				t.Fatal(err)
			}
			other := filepath.Join(dirs[1], filepath.Base(page))
			if b, err := os.ReadFile(other); err != nil || !bytes.Equal(a, b) {
				t.Errorf("%s and %s differ, change both: %v", page, other, err)
			}
		}
	}
}
