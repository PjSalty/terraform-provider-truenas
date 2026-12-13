package types

import (
	"encoding/json"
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

func marshal(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
