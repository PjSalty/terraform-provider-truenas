package provider

import (
	"fmt"
	"os"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// testAccNewIn27 applies a configuration that sets an argument TrueNAS 27.0
// added. On 27.0 and newer it has to settle with the given value, on an older
// server the provider has to refuse it and say why. The steps in more run
// after that on 27.0 and newer.
func testAccNewIn27(t *testing.T, address, argument, value, config string, more ...resource.TestStep) {
	t.Helper()
	if os.Getenv("TF_ACC") == "" {
		t.Skip(skipMsg)
	}
	testAccPreCheck(t)
	c, err := testAccClient()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := testAccCtx()
	defer cancel()
	version, err := c.ServerVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}

	steps := append([]resource.TestStep{{
		Config: config,
		ConfigPlanChecks: resource.ConfigPlanChecks{
			PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
		},
		Check: resource.TestCheckResourceAttr(address, argument, value),
	}}, more...)
	if !version.AtLeast(27, 0) {
		steps = []resource.TestStep{{
			Config: config,
			// Terraform wraps long messages, so any space can be a line break.
			ExpectError: regexp.MustCompile(argument + `\s+requires\s+TrueNAS\s+27\.0`),
		}}
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps:                    steps,
	})
}

func TestAccMailConfigResource_validateCertificate(t *testing.T) {
	testAccNewIn27(t, "truenas_mail_config.test", "validate_certificate", "false", `
resource "truenas_mail_config" "test" {
  fromemail            = "acc@example.com"
  validate_certificate = false
}
`)
}

func TestAccNVMetHostResource_description(t *testing.T) {
	testAccNewIn27(t, "truenas_nvmet_host.test", "description", "backup host", `
resource "truenas_nvmet_host" "test" {
  hostnqn     = "nqn.2014-08.org.nvmexpress:uuid:27272727-1234-5678-1234-567812345678"
  description = "backup host"
}
`)
}

func TestAccSystemAdvancedResource_nvidia(t *testing.T) {
	testAccNewIn27(t, "truenas_system_advanced.test", "nvidia", "false", `
resource "truenas_system_advanced" "test" {
  nvidia = false
}
`)
}

func TestAccVMResource_videoModel(t *testing.T) {
	testAccNewIn27(t, "truenas_vm.test", "video_model", "VIRTIO", fmt.Sprintf(`
resource "truenas_vm" "test" {
  name        = "acctvid%d"
  memory      = 512
  video_model = "VIRTIO"
}
`, shortSuffix()))
}
