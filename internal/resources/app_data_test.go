package resources_test

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// Both data sources read an app that the test installs.
func TestAccAppDataSource_basic(t *testing.T) {
	ws := testAccApps(t)
	const name = "tf-acc-app-data"

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckAppDestroy("truenas_app.custom"),
		Steps: []resource.TestStep{
			{
				Config: testAccAppConfigCustom(name, "one"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				Check: testAccAppWaitRunning(ws, name),
			},
			{
				Config: testAccAppConfigCustom(name, "one") + `
data "truenas_app" "test" {
  id = truenas_app.custom.id
}

data "truenas_apps" "test" {
  depends_on = [truenas_app.custom]
}
`,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.truenas_app.test", "id", name),
					resource.TestCheckResourceAttr("data.truenas_app.test", "state", "RUNNING"),
					resource.TestCheckTypeSetElemNestedAttrs("data.truenas_apps.test", "apps.*", map[string]string{"id": name, "state": "RUNNING"}),
				),
			},
		},
	})
}

func TestAccAppDataSource_notFound(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
provider "truenas" {}

data "truenas_app" "test" {
  id = "definitely-not-installed-99"
}
`,
				ExpectError: regexp.MustCompile(`(?i)not found|404|reading`),
			},
		},
	})
}
