package resources_test

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

func TestAccAlertClasses_basic(t *testing.T) {
	resourceName := "truenas_alertclasses.test"

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccAlertClassesConfigBasic(),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "id", "alertclasses"),
					resource.TestCheckResourceAttr(resourceName, "classes.ZpoolCapacityNotice.level", "NOTICE"),
					resource.TestCheckResourceAttr(resourceName, "classes.ZpoolCapacityNotice.policy", "HOURLY"),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateId:     "alertclasses",
				ImportStateVerify: true,
			},
		},
	})
}

func testAccAlertClassesConfigBasic() string {
	return `
provider "truenas" {}

resource "truenas_alertclasses" "test" {
  classes = {
    ZpoolCapacityNotice = {
      level  = "NOTICE"
      policy = "HOURLY"
    }
  }
}
`
}
