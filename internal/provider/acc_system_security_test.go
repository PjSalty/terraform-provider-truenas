package provider

import (
	"fmt"
	"strconv"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

const systemSecurityAddress = "truenas_system_security.test"

const testAccNTSServer = `
resource "truenas_ntp_server" "test" {
  address = "tf-acc-nts.example.invalid"
  nts     = true
  force   = true
}
`

// TrueNAS does not delete the last server with NTS while require_nts is on, so
// the destroy at the end of this test proves that require_nts is turned off.
func TestAccSystemSecurityResource_update(t *testing.T) {
	requireNTS := func(on bool) string {
		return testAccNTSServer + fmt.Sprintf(`
resource "truenas_system_security" "test" {
  require_nts = %t
  depends_on  = [truenas_ntp_server.test]
}
`, on)
	}
	change := func(on bool) resource.TestStep {
		return resource.TestStep{
			Config: requireNTS(on),
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(systemSecurityAddress, plancheck.ResourceActionUpdate),
				},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
			Check: resource.TestCheckResourceAttr(systemSecurityAddress, "require_nts", strconv.FormatBool(on)),
		}
	}
	testAccNewIn27(t, "truenas_ntp_server.test", "nts", "true", requireNTS(true),
		resource.TestStep{
			ResourceName:      systemSecurityAddress,
			ImportState:       true,
			ImportStateVerify: true,
			ImportStateId:     "system_security",
		},
		// A setting that leaves the configuration keeps its value.
		resource.TestStep{
			Config: testAccNTSServer + `
resource "truenas_system_security" "test" {
  enable_fips = false
  depends_on  = [truenas_ntp_server.test]
}
`,
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
			Check: resource.TestCheckResourceAttr(systemSecurityAddress, "require_nts", "true"),
		},
		change(false),
		change(true),
	)
}
