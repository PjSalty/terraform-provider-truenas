package types

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestSet_json(t *testing.T) {
	for in, want := range map[string]Set{
		`{"$set":["UPPER","LOWER"]}`: {"UPPER", "LOWER"},
		`{"$set":[]}`:                {},
	} {
		var got Set
		if err := json.Unmarshal([]byte(in), &got); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s reads as %v, want %v; %v", in, got, want, err)
		}
		if out, err := json.Marshal(want); err != nil || string(out) != in {
			t.Errorf("%v writes %s, want %s; %v", want, out, in, err)
		}
	}
	if out, err := json.Marshal(Set(nil)); err != nil || string(out) != `{"$set":[]}` {
		t.Errorf("a nil set writes %s, %v", out, err)
	}
	got := Set{"left over"}
	if err := json.Unmarshal([]byte("null"), &got); err != nil || got != nil {
		t.Errorf("null reads as %v, %v", got, err)
	}
	for _, in := range []string{`["UPPER"]`, `{"set":["UPPER"]}`, `"UPPER"`} {
		var got Set
		if err := json.Unmarshal([]byte(in), &got); err == nil {
			t.Errorf("%s was taken for the set %v", in, got)
		}
	}
}
