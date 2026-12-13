package provider

import (
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// clearListSteps applies a resource with a filled list and then without it.
// The refresh after the second apply reads the list back from TrueNAS, so an
// entry that survived there fails the empty plan check.
func clearListSteps(address, list, filled, cleared string) []resource.TestStep {
	settled := []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}
	return []resource.TestStep{
		{
			Config:           filled,
			ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: settled},
			Check:            resource.TestCheckResourceAttr(address, list+".#", "1"),
		},
		{
			Config: cleared,
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate)},
				PostApplyPostRefresh: settled,
			},
			Check: resource.TestCheckNoResourceAttr(address, list+".0"),
		},
	}
}

func TestAccISCSIInitiatorResource_clearInitiators(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip(skipMsg)
	}
	config := `
resource "truenas_iscsi_initiator" "test" {
  comment    = "clear list"
  initiators = [%s]
}
`
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: clearListSteps("truenas_iscsi_initiator.test", "initiators",
			fmt.Sprintf(config, `"iqn.2005-10.org.example:host1"`), fmt.Sprintf(config, "")),
	})
}

func TestAccISCSITargetResource_clearGroups(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip(skipMsg)
	}
	name := fmt.Sprintf("acctclr%d", shortSuffix())
	config := func(groups string) string {
		return fmt.Sprintf(`
resource "truenas_iscsi_portal" "test" {
  comment = %[1]q
  listen  = [{ ip = "0.0.0.0" }]
}

resource "truenas_iscsi_target" "test" {
  name = %[1]q
%[2]s
}
`, name, groups)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: clearListSteps("truenas_iscsi_target.test", "groups",
			config(`  groups = [{ portal = truenas_iscsi_portal.test.id, auth_method = "NONE" }]`), config("")),
	})
}

func TestAccNetworkConfigResource_clearHosts(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip(skipMsg)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: clearListSteps("truenas_network_config.test", "hosts",
			`
resource "truenas_network_config" "test" {
  hosts = ["192.0.2.10 nas.example.invalid"]
}
`, `
resource "truenas_network_config" "test" {
}
`),
	})
}
