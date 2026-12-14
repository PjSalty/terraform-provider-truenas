package resources_test

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/PjSalty/terraform-provider-truenas/internal/acctest"
	"github.com/PjSalty/terraform-provider-truenas/internal/wsclient"
)

const cloudBackupAddress = "truenas_cloud_backup.test"

// testAccCloudBackup backs up to a bucket of the same TrueNAS, because creating
// the task already opens the repository. Only 27.0 and newer have an S3 service.
func testAccCloudBackup(name, password, arguments string) string {
	return testAccS3Bucket(name, "") + testAccS3Service(true) + fmt.Sprintf(`
resource "truenas_s3_access_key" "backup" {
  name     = %q
  username = truenas_user.s3.username
}
`, name) + testAccCloudSource(name, "http://127.0.0.1:9000",
		"truenas_s3_access_key.backup.access_key", "truenas_s3_access_key.backup.secret") + fmt.Sprintf(`
resource "truenas_cloud_backup" "test" {
  path            = truenas_dataset.source.mount_point
  credentials     = tonumber(truenas_cloudsync_credential.test.id)
  attributes_json = jsonencode({ bucket = truenas_s3_bucket.test.name, folder = "a" })
  password        = %q
%s

  depends_on = [truenas_service.s3]
}
`, password, arguments)
}

func TestAccCloudBackup_basic(t *testing.T) {
	name := fmt.Sprintf("tf-acc-cb-%d", acctest.ShortSuffix())

	testAccS3Case(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckCloudBackupDestroy,
		Steps: []resource.TestStep{
			{
				Config:           testAccCloudBackup(name, "acctest-one", `  keep_last = 5`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(cloudBackupAddress, "keep_last", "5"),
					resource.TestCheckResourceAttr(cloudBackupAddress, "transfer_setting", "DEFAULT"),
					resource.TestCheckResourceAttr(cloudBackupAddress, "enabled", "true"),
					resource.TestCheckResourceAttr(cloudBackupAddress, "attributes_json", `{"bucket":"`+name+`","folder":"a"}`),
					resource.TestCheckNoResourceAttr(cloudBackupAddress, "include"),
					resource.TestCheckNoResourceAttr(cloudBackupAddress, "exclude"),
				),
			},
			{
				ResourceName:            cloudBackupAddress,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"password", "attributes_json"},
			},
		},
	})
}

// The lists that are taken out again are emptied on the server. A password
// that does not open the repository is refused, and changes nothing.
func TestAccCloudBackup_update(t *testing.T) {
	name := fmt.Sprintf("tf-acc-cb-%d", acctest.ShortSuffix())
	inPlace := []plancheck.PlanCheck{plancheck.ExpectResourceAction(cloudBackupAddress, plancheck.ResourceActionUpdate)}

	testAccS3Case(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckCloudBackupDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccCloudBackup(name, "acctest-one", `
  keep_last   = 5
  description = "acctest"
  include     = ["*.txt"]
  exclude     = ["*.tmp", "cache"]`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(cloudBackupAddress, "include.#", "1"),
					resource.TestCheckResourceAttr(cloudBackupAddress, "exclude.1", "cache"),
				),
			},
			{
				Config:      testAccCloudBackup(name, "acctest-two", `  keep_last = 6`),
				ExpectError: regexp.MustCompile(`cloud_backup_update\.password:`),
			},
			{
				Config: testAccCloudBackup(name, "acctest-one", `
  keep_last        = 7
  enabled          = false
  snapshot         = true
  transfer_setting = "PERFORMANCE"
  schedule_hour    = "3"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: inPlace, PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(cloudBackupAddress, "keep_last", "7"),
					resource.TestCheckResourceAttr(cloudBackupAddress, "description", ""),
					resource.TestCheckResourceAttr(cloudBackupAddress, "transfer_setting", "PERFORMANCE"),
					testAccS3Record(cloudBackupAddress, func(c *wsclient.Client, id int) error {
						ctx, cancel := acctest.Ctx()
						defer cancel()
						backup, err := c.GetCloudBackup(ctx, id)
						if err == nil && len(backup.Include)+len(backup.Exclude) > 0 {
							err = fmt.Errorf("TrueNAS still includes %v and excludes %v", backup.Include, backup.Exclude)
						}
						return err
					}),
				),
			},
		},
	})
}

func TestAccCloudBackup_disappears(t *testing.T) {
	name := fmt.Sprintf("tf-acc-cb-%d", acctest.ShortSuffix())

	testAccS3Case(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckCloudBackupDestroy,
		Steps: []resource.TestStep{{
			Config: testAccCloudBackup(name, "acctest-one", `  keep_last = 5`),
			Check: testAccS3Record(cloudBackupAddress, func(c *wsclient.Client, id int) error {
				ctx, cancel := acctest.Ctx()
				defer cancel()
				return c.DeleteCloudBackup(ctx, id)
			}),
			ExpectNonEmptyPlan: true,
		}},
	})
}

// A server without an S3 service cannot store a backup of its own. It gets as
// far as the credential, which shows that it accepts the request.
func TestAccCloudBackup_unknownCredential(t *testing.T) {
	name := fmt.Sprintf("tf-acc-cb-%d", acctest.ShortSuffix())

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckCloudBackupDestroy,
		Steps: []resource.TestStep{{
			Config: fmt.Sprintf(`
resource "truenas_dataset" "source" {
  pool = %q
  name = %q
}

resource "truenas_cloud_backup" "test" {
  path            = truenas_dataset.source.mount_point
  credentials     = 999999
  attributes_json = jsonencode({ bucket = "acctest", folder = "" })
  password        = "acctest"
  keep_last       = 1
  include         = ["*.txt"]
}
`, testAccDatasetPool(), name),
			ExpectError: regexp.MustCompile(`cloud_backup_create\.credentials:`),
		}},
	})
}

// testAccCheckCloudBackupDestroy also removes the dataset of the bucket, which
// outlives it.
func testAccCheckCloudBackupDestroy(s *terraform.State) error {
	if err := testAccS3Record(cloudBackupAddress, func(c *wsclient.Client, id int) error {
		ctx, cancel := acctest.Ctx()
		defer cancel()
		return testAccS3Gone(c.GetCloudBackup(ctx, id))
	})(s); err != nil {
		return err
	}
	return testAccCheckS3BucketDestroy(s)
}
