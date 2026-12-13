package resources_test

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

const systemSecurityAddress = "truenas_system_security.test"

// Without a license TrueNAS takes every setting in its off form only, which is
// enough to prove the requests and the round trip on both versions.
func TestAccSystemSecurity_basic(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
resource "truenas_system_security" "test" {
  enable_fips                 = false
  enable_gpos_stig            = false
  min_password_age            = 0
  max_password_age            = 0
  password_complexity_ruleset = []
  min_password_length         = 0
  password_history_length     = 0
}
`,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(systemSecurityAddress, "enable_fips", "false"),
					resource.TestCheckResourceAttr(systemSecurityAddress, "min_password_length", "0"),
					resource.TestCheckResourceAttr(systemSecurityAddress, "password_complexity_ruleset.#", "0"),
				),
			},
			{
				ResourceName:      systemSecurityAddress,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateId:     "system_security",
			},
		},
	})
}
