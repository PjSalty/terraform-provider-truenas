package types

import (
	"encoding/json"
	"testing"
)

func TestApp_CatalogSource(t *testing.T) {
	for _, tc := range []struct{ metadata, name, train string }{
		{`{"name":"plex","train":"stable","version":"1.1.23"}`, "plex", "stable"},
		{`null`, "", ""},
		{``, "", ""},
		{`{"name":1}`, "", ""},
	} {
		name, train := (&App{Metadata: json.RawMessage(tc.metadata)}).CatalogSource()
		if name != tc.name || train != tc.train {
			t.Errorf("CatalogSource() of %q = %q, %q, want %q, %q", tc.metadata, name, train, tc.name, tc.train)
		}
	}
}
