package resources_test

import (
	"fmt"
	"os"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"

	"github.com/PjSalty/terraform-provider-truenas/internal/acctest"
)

// TestAccNetworkInterfaceDataSource_basic reads the first interface the target
// has. It creates none, because that can cut the target off from the network.
func TestAccNetworkInterfaceDataSource_basic(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip(acctest.SkipMsg)
	}
	testAccPreCheck(t)
	c, err := acctest.Client()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := acctest.Ctx()
	defer cancel()
	interfaces, err := c.ListInterfaces(ctx)
	if err != nil || len(interfaces) == 0 {
		t.Fatalf("listing the network interfaces: %d found, %v", len(interfaces), err)
	}
	name := interfaces[0].Name
	dataSourceName := "data.truenas_network_interface.test"

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
provider "truenas" {}

data "truenas_network_interface" "test" {
  id = %q
}
`, name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(dataSourceName, "id", name),
					resource.TestCheckResourceAttr(dataSourceName, "name", name),
				),
			},
		},
	})
}

func TestAccNetworkInterfaceDataSource_notFound(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
provider "truenas" {}

data "truenas_network_interface" "test" {
  id = "definitely-not-a-real-interface-99"
}
`,
				ExpectError: regexp.MustCompile(`(?i)not found|404|reading`),
			},
		},
	})
}
