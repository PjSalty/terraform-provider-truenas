package resources_test

import (
	"fmt"
	"strconv"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/PjSalty/terraform-provider-truenas/internal/acctest"
	"github.com/PjSalty/terraform-provider-truenas/internal/wsclient"
)

func TestAccScrubTask_basic(t *testing.T) {
	resourceName := "truenas_scrub_task.test"

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckScrubTaskDestroy(resourceName),
		Steps: []resource.TestStep{
			{
				Config: testAccScrubTaskConfigBasic(),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(resourceName, "id"),
					resource.TestCheckResourceAttr(resourceName, "threshold", "35"),
					resource.TestCheckResourceAttr(resourceName, "enabled", "true"),
					resource.TestCheckResourceAttr(resourceName, "schedule_dow", "7"),
				),
			},
			// Import
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

func testAccCheckScrubTaskDestroy(resourceName string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[resourceName]
		if !ok {
			return nil
		}
		if rs.Primary.ID == "" {
			return fmt.Errorf("scrub task ID not set")
		}
		id, err := strconv.Atoi(rs.Primary.ID)
		if err != nil {
			return fmt.Errorf("scrub task ID %q is not numeric: %w", rs.Primary.ID, err)
		}
		c, err := acctest.Client()
		if err != nil {
			return fmt.Errorf("building API client: %w", err)
		}
		ctx, cancel := acctest.Ctx()
		defer cancel()
		_, err = c.GetScrubTask(ctx, id)
		if err == nil {
			return fmt.Errorf("scrub task %d still exists upstream after Terraform removed it", id)
		}
		if !wsclient.IsNotFound(err) {
			return fmt.Errorf("unexpected error checking removal of scrub task %d: %w", id, err)
		}
		return nil
	}
}

func testAccCheckScrubTaskExists(resourceName string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[resourceName]
		if !ok {
			return fmt.Errorf("not found in state: %s", resourceName)
		}
		id, err := strconv.Atoi(rs.Primary.ID)
		if err != nil {
			return err
		}
		c, err := acctest.Client()
		if err != nil {
			return err
		}
		ctx, cancel := acctest.Ctx()
		defer cancel()
		if _, err := c.GetScrubTask(ctx, id); err != nil {
			return fmt.Errorf("scrub task %d should exist but lookup failed: %w", id, err)
		}
		return nil
	}
}

func testAccCheckScrubTaskDisappears(resourceName string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[resourceName]
		if !ok {
			return fmt.Errorf("not found in state: %s", resourceName)
		}
		id, err := strconv.Atoi(rs.Primary.ID)
		if err != nil {
			return err
		}
		c, err := acctest.Client()
		if err != nil {
			return err
		}
		ctx, cancel := acctest.Ctx()
		defer cancel()
		if err := c.DeleteScrubTask(ctx, id); err != nil {
			return fmt.Errorf("out-of-band delete of scrub task %d failed: %w", id, err)
		}
		return nil
	}
}

func TestAccScrubTask_disappears(t *testing.T) {
	resourceName := "truenas_scrub_task.test"

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckScrubTaskDestroy(resourceName),
		Steps: []resource.TestStep{
			{
				Config: testAccScrubTaskConfigBasic(),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				Check: testAccCheckScrubTaskExists(resourceName),
			},
			{
				Config:             testAccScrubTaskConfigBasic(),
				Check:              testAccCheckScrubTaskDisappears(resourceName),
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

func testAccScrubTaskConfigBasic() string {
	return `
provider "truenas" {}

data "truenas_pool" "test" {
  name = "test"
}

resource "truenas_scrub_task" "test" {
  pool         = data.truenas_pool.test.id
  threshold    = 35
  schedule_dow = "7"
}
`
}
