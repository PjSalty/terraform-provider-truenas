package resources_test

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"

	"github.com/PjSalty/terraform-provider-truenas/internal/acctest"
)

// The S3 service is new in TrueNAS 27.0. testAccS3Case runs the test there.
// On an older server it applies the first step and expects the provider to
// say which version the service needs.
func testAccS3Case(t *testing.T, tc resource.TestCase) {
	t.Helper()
	if acctest.SkipIfNoAcc(t) {
		return
	}
	testAccPreCheck(t)
	c, err := acctest.Client()
	if err != nil {
		t.Fatalf("building API client: %v", err)
	}
	ctx, cancel := acctest.Ctx()
	defer cancel()
	version, err := c.ServerVersion(ctx)
	if err != nil {
		t.Fatalf("reading the server version: %v", err)
	}
	if !version.AtLeast(27, 0) {
		tc.Steps = []resource.TestStep{{
			Config: tc.Steps[0].Config,
			// Terraform wraps long messages, so any space can be a line break.
			ExpectError: regexp.MustCompile(`S3\s+service\s+requires\s+TrueNAS\s+27\.0`),
		}}
	}
	tc.ProtoV6ProviderFactories = testAccProtoV6ProviderFactories
	resource.Test(t, tc)
}

// s3ConfigDefaults is what a fresh TrueNAS has. Delete on this singleton is a
// no-op, so the last step of every test puts it back.
const s3ConfigDefaults = `
resource "truenas_s3_config" "test" {
  listeners              = []
  servers                = 1
  certificate            = 0
  region                 = ""
  log_level              = "NOTICE"
  default_audit          = []
  default_audit_overflow = "DROP"
  global_grants          = []
  managed_root_dataset   = ""
}
`

func TestAccS3Config_basic(t *testing.T) {
	resourceName := "truenas_s3_config.test"

	testAccS3Case(t, resource.TestCase{
		PreCheck: func() { testAccPreCheck(t) },
		Steps: []resource.TestStep{
			{
				Config:           s3ConfigDefaults,
				ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "id", "s3_config"),
					resource.TestCheckResourceAttr(resourceName, "listeners.#", "0"),
					resource.TestCheckResourceAttr(resourceName, "servers", "1"),
				),
			},
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateId:     "s3_config",
				ImportStateVerify: true,
			},
			{
				// Nothing configured: every value is read back and kept.
				Config:           `resource "truenas_s3_config" "test" {}`,
				ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check:            resource.TestCheckResourceAttr(resourceName, "log_level", "NOTICE"),
			},
		},
	})
}

// The service runs during this test, so each change also has to be one the
// S3 service accepts: TrueNAS fails the call when the service refuses its
// configuration.
func TestAccS3Config_update(t *testing.T) {
	resourceName := "truenas_s3_config.test"
	service := testAccS3Service(true)

	testAccS3Case(t, resource.TestCase{
		PreCheck: func() { testAccPreCheck(t) },
		Steps: []resource.TestStep{
			{
				Config:           s3ConfigDefaults + service,
				ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check:            resource.TestCheckResourceAttr("truenas_service.s3", "state", "RUNNING"),
			},
			{
				Config: service + `
resource "truenas_s3_config" "test" {
  listeners = [
    { address = "0.0.0.0" },
    { address = "0.0.0.0", port = 9443, tls = true },
  ]
  region        = "home"
  log_level     = "INFO"
  global_grants = [{ principal_type = "EVERYONE", access = "READONLY" }]
}
`,
				ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "listeners.#", "2"),
					resource.TestCheckResourceAttr(resourceName, "listeners.0.port", "9000"),
					resource.TestCheckResourceAttr(resourceName, "listeners.0.tls", "false"),
					resource.TestCheckResourceAttr(resourceName, "listeners.1.port", "9443"),
					resource.TestCheckResourceAttr(resourceName, "listeners.1.tls", "true"),
					resource.TestCheckResourceAttr(resourceName, "region", "home"),
					resource.TestCheckResourceAttr(resourceName, "log_level", "INFO"),
					resource.TestCheckTypeSetElemNestedAttrs(resourceName, "global_grants.*", map[string]string{
						"principal_type": "EVERYONE", "access": "READONLY",
					}),
				),
			},
			{
				Config:           s3ConfigDefaults + testAccS3Service(false),
				ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "listeners.#", "0"),
					resource.TestCheckResourceAttr(resourceName, "global_grants.#", "0"),
					resource.TestCheckResourceAttr(resourceName, "region", ""),
				),
			},
		},
	})
}

func testAccS3Service(enable bool) string {
	return fmt.Sprintf(`
resource "truenas_service" "s3" {
  service = "s3"
  enable  = %t
}
`, enable)
}

// testAccS3User is an account for a key or a bucket: root cannot have either.
func testAccS3User(username string) string {
	return fmt.Sprintf(`
resource "truenas_user" "s3" {
  username  = %q
  full_name = "S3 test"
  password  = "TestP@ssw0rd123!"
}
`, username)
}
