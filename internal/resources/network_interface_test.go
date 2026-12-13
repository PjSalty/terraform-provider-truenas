package resources_test

import (
	"testing"
)

// TestAccNetworkInterface_vlan is a placeholder. Writing it needs a physical
// parent interface that the target does not need for its own API.
func TestAccNetworkInterface_vlan(t *testing.T) {
	t.Skip("no acceptance test yet: needs a known physical parent interface on the target box. There is no body here to enable, so setting TF_ACC changes nothing; writing the test is the work.")
}
