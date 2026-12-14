package types

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"reflect"
	"strings"
	"testing"
)

// An empty list in an update clears the stored one, so it has to be in the
// request. A nil list means the configuration says nothing about it, so it
// must not be.
func TestUpdateRequestsSendEmptyLists(t *testing.T) {
	cases := []struct {
		name, key     string
		empty, absent any
	}{
		{"iscsi initiator", "initiators", ISCSIInitiatorUpdateRequest{Initiators: []string{}}, ISCSIInitiatorUpdateRequest{}},
		{"iscsi target", "groups", ISCSITargetUpdateRequest{Groups: []ISCSITargetGroup{}}, ISCSITargetUpdateRequest{}},
		{"network config", "hosts", FullNetworkConfigUpdateRequest{Hosts: []string{}}, FullNetworkConfigUpdateRequest{}},
		{"network interface", "aliases", NetworkInterfaceUpdateRequest{Aliases: []NetworkInterfaceAlias{}}, NetworkInterfaceUpdateRequest{}},
		{"nfs config", "bindip", NFSConfigUpdateRequest{BindIP: []string{}}, NFSConfigUpdateRequest{}},
		{"nfs share", "hosts", NFSShareUpdateRequest{Hosts: []string{}}, NFSShareUpdateRequest{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := marshal(t, tc.empty); !strings.Contains(got, `"`+tc.key+`":[]`) {
				t.Errorf("empty %s is missing from %s", tc.key, got)
			}
			if got := marshal(t, tc.absent); strings.Contains(got, `"`+tc.key+`"`) {
				t.Errorf("unset %s was sent in %s", tc.key, got)
			}
		})
	}
}

// Comments and the like can be emptied. With omitempty a plain string cannot,
// because "" is left out of the request and the server keeps the old text.
func TestUpdateRequestsCanEmptyTexts(t *testing.T) {
	texts := map[string]bool{"alias": true, "comment": true, "comments": true, "desc": true, "description": true}
	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, file := range files {
		if !strings.HasSuffix(file.Name(), ".go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file.Name(), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(parsed, func(n ast.Node) bool {
			spec, ok := n.(*ast.TypeSpec)
			if !ok {
				return true
			}
			body, ok := spec.Type.(*ast.StructType)
			if !ok || !strings.HasSuffix(spec.Name.Name, "UpdateRequest") {
				return false
			}
			for _, field := range body.Fields.List {
				if field.Tag == nil {
					continue
				}
				name, options, _ := strings.Cut(reflect.StructTag(strings.Trim(field.Tag.Value, "`")).Get("json"), ",")
				if !texts[name] {
					continue
				}
				checked++
				if kind, plain := field.Type.(*ast.Ident); plain && kind.Name == "string" && options == "omitempty" {
					t.Errorf("%s: %s cannot be emptied, make it a *string", spec.Name.Name, name)
				}
			}
			return false
		})
	}
	if checked < 15 {
		t.Errorf("found only %d texts, so this test no longer sees the requests", checked)
	}
}

func marshal(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
