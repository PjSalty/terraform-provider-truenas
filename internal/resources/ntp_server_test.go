package resources_test

import (
	"fmt"
	"strconv"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/PjSalty/terraform-provider-truenas/internal/acctest"
)

const ntpServerAddress = "truenas_ntp_server.test"

// The name does not exist, and force makes TrueNAS save it all the same: the
// tests must not depend on a time server on the internet.
func testAccNTPServer(host, extra string) string {
	return fmt.Sprintf(`
resource "truenas_ntp_server" "test" {
  address = %q
  force   = true
%s
}
`, host, extra)
}

func testAccNTPServerName() string {
	return fmt.Sprintf("tf-acc-ntp-%d.example.invalid", acctest.ShortSuffix())
}

func TestAccNTPServer_basic(t *testing.T) {
	host := testAccNTPServerName()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckNTPServerDestroy,
		Steps: []resource.TestStep{
			{
				Config:           testAccNTPServer(host, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(ntpServerAddress, "address", host),
					resource.TestCheckResourceAttr(ntpServerAddress, "burst", "false"),
					resource.TestCheckResourceAttr(ntpServerAddress, "iburst", "true"),
					resource.TestCheckResourceAttr(ntpServerAddress, "prefer", "false"),
					resource.TestCheckResourceAttr(ntpServerAddress, "minpoll", "6"),
					resource.TestCheckResourceAttr(ntpServerAddress, "maxpoll", "10"),
					resource.TestCheckResourceAttr(ntpServerAddress, "nts", "false"),
				),
			},
			{
				ResourceName:            ntpServerAddress,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"force"}, // TrueNAS does not store it
			},
		},
	})
}

func TestAccNTPServer_update(t *testing.T) {
	first, second := testAccNTPServerName(), testAccNTPServerName()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckNTPServerDestroy,
		Steps: []resource.TestStep{
			{
				Config:           testAccNTPServer(first, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check:            resource.TestCheckResourceAttr(ntpServerAddress, "address", first),
			},
			{
				Config: testAccNTPServer(second, `
  burst   = true
  iburst  = false
  prefer  = true
  minpoll = 4
  maxpoll = 8
`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(ntpServerAddress, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(ntpServerAddress, "address", second),
					resource.TestCheckResourceAttr(ntpServerAddress, "burst", "true"),
					resource.TestCheckResourceAttr(ntpServerAddress, "iburst", "false"),
					resource.TestCheckResourceAttr(ntpServerAddress, "prefer", "true"),
					resource.TestCheckResourceAttr(ntpServerAddress, "minpoll", "4"),
					resource.TestCheckResourceAttr(ntpServerAddress, "maxpoll", "8"),
				),
			},
		},
	})
}

func TestAccNTPServer_disappears(t *testing.T) {
	host := testAccNTPServerName()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckNTPServerDestroy,
		Steps: []resource.TestStep{
			{
				Config:           testAccNTPServer(host, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			},
			{
				Config:             testAccNTPServer(host, ""),
				Check:              testAccCheckNTPServerDisappears,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

func testAccCheckNTPServerDisappears(s *terraform.State) error {
	rs, ok := s.RootModule().Resources[ntpServerAddress]
	if !ok {
		return fmt.Errorf("%s is not in state", ntpServerAddress)
	}
	id, err := strconv.Atoi(rs.Primary.ID)
	if err != nil {
		return fmt.Errorf("parsing the ID %q: %w", rs.Primary.ID, err)
	}
	c, err := acctest.Client()
	if err != nil {
		return err
	}
	ctx, cancel := acctest.Ctx()
	defer cancel()
	return c.DeleteNTPServer(ctx, id)
}

func testAccCheckNTPServerDestroy(s *terraform.State) error {
	c, err := acctest.Client()
	if err != nil {
		return err
	}
	ctx, cancel := acctest.Ctx()
	defer cancel()
	servers, err := c.ListNTPServers(ctx)
	if err != nil {
		return err
	}
	for _, rs := range s.RootModule().Resources {
		for _, server := range servers {
			if rs.Type == "truenas_ntp_server" && rs.Primary.ID == strconv.Itoa(server.ID) {
				return fmt.Errorf("time server %s is still there", server.Address)
			}
		}
	}
	return nil
}
