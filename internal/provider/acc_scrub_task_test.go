package provider

import (
	"fmt"
	"os"
	"strconv"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// The scrub task resource takes a numeric pool ID, so every test in
// this file stitches in the truenas_pool data source to look up the
// `test` pool's ID at apply time.
const scrubTaskPoolLookup = `
data "truenas_pool" "test" {
  name = "test"
}
`

// TestAccScrubTaskResource_basic creates a scrub task against the test
// pool and verifies import + state round-trip.
func TestAccScrubTaskResource_basic(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip(skipMsg)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: scrubTaskPoolLookup + `
resource "truenas_scrub_task" "test" {
  pool        = data.truenas_pool.test.id
  threshold   = 35
  description = "acctest scrub initial"
}
`,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("truenas_scrub_task.test", plancheck.ResourceActionCreate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("truenas_scrub_task.test", "threshold", "35"),
					resource.TestCheckResourceAttr("truenas_scrub_task.test", "description", "acctest scrub initial"),
					resource.TestCheckResourceAttrSet("truenas_scrub_task.test", "id"),
					resource.TestCheckResourceAttrSet("truenas_scrub_task.test", "pool_name"),
				),
			},
			{
				ResourceName:      "truenas_scrub_task.test",
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

// TestAccScrubTaskResource_disappears verifies that out-of-band deletion
// of the scrub task causes Terraform to detect drift on the next plan.
func TestAccScrubTaskResource_disappears(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip(skipMsg)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: scrubTaskPoolLookup + `
resource "truenas_scrub_task" "test" {
  pool        = data.truenas_pool.test.id
  threshold   = 42
  description = "acctest scrub disappears"
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("truenas_scrub_task.test", "id"),
					func(s *terraform.State) error {
						rs, ok := s.RootModule().Resources["truenas_scrub_task.test"]
						if !ok {
							return fmt.Errorf("resource truenas_scrub_task.test not found")
						}
						id, err := strconv.Atoi(rs.Primary.ID)
						if err != nil {
							return fmt.Errorf("scrub task id %q not numeric: %w", rs.Primary.ID, err)
						}
						c, err := testAccClient()
						if err != nil {
							return err
						}
						ctx, cancel := testAccCtx()
						defer cancel()
						return c.DeleteScrubTask(ctx, id)
					},
				),
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

// TestAccScrubTaskResource_update toggles threshold and description
// across apply steps to prove the Update path works end-to-end.
func TestAccScrubTaskResource_update(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip(skipMsg)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: scrubTaskPoolLookup + `
resource "truenas_scrub_task" "test" {
  pool        = data.truenas_pool.test.id
  threshold   = 35
  description = "initial"
}
`,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("truenas_scrub_task.test", "threshold", "35"),
					resource.TestCheckResourceAttr("truenas_scrub_task.test", "description", "initial"),
				),
			},
			{
				Config: scrubTaskPoolLookup + `
resource "truenas_scrub_task" "test" {
  pool        = data.truenas_pool.test.id
  threshold   = 60
  description = "updated"
}
`,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("truenas_scrub_task.test", plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("truenas_scrub_task.test", "threshold", "60"),
					resource.TestCheckResourceAttr("truenas_scrub_task.test", "description", "updated"),
				),
			},
			{
				// Zero, an emptied description and the documented schedule.
				Config: scrubTaskPoolLookup + `
resource "truenas_scrub_task" "test" {
  pool            = data.truenas_pool.test.id
  threshold       = 0
  schedule_minute = "0"
  schedule_hour   = "0"
  schedule_dow    = "0"
}
`,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("truenas_scrub_task.test", "threshold", "0"),
					resource.TestCheckResourceAttr("truenas_scrub_task.test", "description", ""),
				),
			},
		},
	})
}
