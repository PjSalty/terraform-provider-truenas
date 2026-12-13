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

const s3AccessKeyAddress = "truenas_s3_access_key.test"

func testAccS3AccessKey(name, extra string) string {
	return testAccS3User(name) + fmt.Sprintf(`
resource "truenas_s3_access_key" "test" {
  name     = %q
  username = truenas_user.s3.username
%s
}
`, name, extra)
}

func TestAccS3AccessKey_basic(t *testing.T) {
	name := fmt.Sprintf("tf-acc-s3k-%d", acctest.ShortSuffix())

	testAccS3Case(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckS3AccessKeyDestroy,
		Steps: []resource.TestStep{
			{
				Config:           testAccS3AccessKey(name, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(s3AccessKeyAddress, "name", name),
					resource.TestCheckResourceAttr(s3AccessKeyAddress, "username", name),
					resource.TestCheckResourceAttr(s3AccessKeyAddress, "status", "ENABLED"),
					resource.TestCheckResourceAttrSet(s3AccessKeyAddress, "access_key"),
					resource.TestCheckResourceAttrSet(s3AccessKeyAddress, "secret"),
					resource.TestCheckNoResourceAttr(s3AccessKeyAddress, "expires_at"),
				),
			},
			{
				ResourceName:            s3AccessKeyAddress,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"secret"}, // returned by a create only
			},
		},
	})
}

// A rename, an expiry and a disabled key are changes in place, and the
// generated secret survives them.
func TestAccS3AccessKey_update(t *testing.T) {
	name := fmt.Sprintf("tf-acc-s3k-%d", acctest.ShortSuffix())
	var secret string
	inPlace := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(s3AccessKeyAddress, plancheck.ResourceActionUpdate),
	}

	testAccS3Case(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckS3AccessKeyDestroy,
		Steps: []resource.TestStep{
			{
				Config:           testAccS3AccessKey(name, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check: resource.TestCheckResourceAttrWith(s3AccessKeyAddress, "secret", func(v string) error {
					secret = v
					return nil
				}),
			},
			{
				Config: testAccS3AccessKey(name, `
  enabled    = false
  expires_at = "2040-01-31T00:00:00-06:00"
`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             inPlace,
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(s3AccessKeyAddress, "status", "DISABLED"),
					resource.TestCheckResourceAttr(s3AccessKeyAddress, "expires_at", "2040-01-31T00:00:00-06:00"),
					resource.TestCheckResourceAttrWith(s3AccessKeyAddress, "secret", func(v string) error {
						if v != secret {
							return fmt.Errorf("the secret changed with an update in place")
						}
						return nil
					}),
				),
			},
			{
				Config: testAccS3AccessKey(name, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             inPlace,
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(s3AccessKeyAddress, "status", "ENABLED"),
					resource.TestCheckNoResourceAttr(s3AccessKeyAddress, "expires_at"),
				),
			},
		},
	})
}

// A key ID and secret from the configuration are the ones TrueNAS stores.
func TestAccS3AccessKey_chosenSecret(t *testing.T) {
	name := fmt.Sprintf("tf-acc-s3k-%d", acctest.ShortSuffix())

	testAccS3Case(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckS3AccessKeyDestroy,
		Steps: []resource.TestStep{{
			Config: testAccS3AccessKey(name, `
  access_key = "TFACCEXAMPLE0000"
  secret     = "tf-acc-not-a-real-secret"
`),
			ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(s3AccessKeyAddress, "access_key", "TFACCEXAMPLE0000"),
				resource.TestCheckResourceAttr(s3AccessKeyAddress, "secret", "tf-acc-not-a-real-secret"),
			),
		}},
	})
}

func TestAccS3AccessKey_disappears(t *testing.T) {
	name := fmt.Sprintf("tf-acc-s3k-%d", acctest.ShortSuffix())

	testAccS3Case(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckS3AccessKeyDestroy,
		Steps: []resource.TestStep{
			{Config: testAccS3AccessKey(name, ""), ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
			{
				Config: testAccS3AccessKey(name, ""),
				Check: testAccS3Record(s3AccessKeyAddress, func(c *wsclient.Client, id int) error {
					ctx, cancel := acctest.Ctx()
					defer cancel()
					return c.DeleteS3AccessKey(ctx, id)
				}),
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

// testAccS3Record runs check with the ID a resource has in state. A resource
// that is not in state passes, which is the case on a server without S3.
func testAccS3Record(address string, check func(c *wsclient.Client, id int) error) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[address]
		if !ok {
			return nil
		}
		id, err := strconv.Atoi(rs.Primary.ID)
		if err != nil {
			return fmt.Errorf("%s has the ID %q: %w", address, rs.Primary.ID, err)
		}
		c, err := acctest.Client()
		if err != nil {
			return fmt.Errorf("building API client: %w", err)
		}
		return check(c, id)
	}
}

// testAccS3Gone takes the answer to a read after a destroy, and wants it to be
// that the record does not exist.
func testAccS3Gone[T any](record *T, err error) error {
	switch {
	case err == nil:
		return fmt.Errorf("still there after the destroy: %+v", *record)
	case !wsclient.IsNotFound(err):
		return fmt.Errorf("reading after the destroy: %w", err)
	}
	return nil
}

func testAccCheckS3AccessKeyDestroy(s *terraform.State) error {
	return testAccS3Record(s3AccessKeyAddress, func(c *wsclient.Client, id int) error {
		ctx, cancel := acctest.Ctx()
		defer cancel()
		return testAccS3Gone(c.GetS3AccessKey(ctx, id))
	})(s)
}
