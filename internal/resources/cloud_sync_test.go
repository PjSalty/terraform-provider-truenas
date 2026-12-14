package resources_test

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/PjSalty/terraform-provider-truenas/internal/acctest"
	"github.com/PjSalty/terraform-provider-truenas/internal/wsclient"
)

const cloudSyncAddress = "truenas_cloud_sync.test"

// testAccCloudSource is the dataset a cloud task reads, and the credential of
// the bucket it writes to. The keys are expressions.
func testAccCloudSource(name, endpoint, accessKey, secret string) string {
	return fmt.Sprintf(`
resource "truenas_dataset" "source" {
  pool = %q
  name = "%s-src"
}

resource "truenas_cloudsync_credential" "test" {
  name          = %q
  provider_type = "S3"
  provider_attributes_json = jsonencode({
    access_key_id     = %s
    secret_access_key = %s
    endpoint          = %q
    region            = "us-east-1"
  })
}
`, testAccDatasetPool(), name, name, accessKey, secret, endpoint)
}

// testAccCloudSync is a task that TrueNAS stores without asking the cloud: the
// credential has a region, so there is no need to look up that of the bucket.
func testAccCloudSync(name, arguments string) string {
	return testAccCloudSource(name, "http://127.0.0.1:9", `"AKIAACCTEST"`, `"acctest"`) + fmt.Sprintf(`
resource "truenas_cloud_sync" "test" {
  path        = truenas_dataset.source.mount_point
  credentials = tonumber(truenas_cloudsync_credential.test.id)
  direction   = "PUSH"
%s
}
`, arguments)
}

func TestAccCloudSync_basic(t *testing.T) {
	name := fmt.Sprintf("tf-acc-cs-%d", acctest.ShortSuffix())

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckCloudSyncDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccCloudSync(name, `
  transfer_mode   = "COPY"
  attributes_json = jsonencode({ bucket = "acctest", folder = "a" })`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(cloudSyncAddress, "path", "/mnt/"+testAccDatasetPool()+"/"+name+"-src"),
					resource.TestCheckResourceAttrPair(cloudSyncAddress, "credentials", "truenas_cloudsync_credential.test", "id"),
					resource.TestCheckResourceAttr(cloudSyncAddress, "description", ""),
					resource.TestCheckResourceAttr(cloudSyncAddress, "enabled", "true"),
					resource.TestCheckResourceAttr(cloudSyncAddress, "attributes_json", `{"bucket":"acctest","folder":"a"}`),
				),
			},
			{
				ResourceName:            cloudSyncAddress,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"attributes_json"},
			},
		},
	})
}

func TestAccCloudSync_update(t *testing.T) {
	name := fmt.Sprintf("tf-acc-cs-%d", acctest.ShortSuffix())
	inPlace := []plancheck.PlanCheck{plancheck.ExpectResourceAction(cloudSyncAddress, plancheck.ResourceActionUpdate)}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckCloudSyncDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccCloudSync(name, `
  transfer_mode   = "COPY"
  description     = "acctest"
  attributes_json = jsonencode({ bucket = "acctest", folder = "a" })`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check:            resource.TestCheckResourceAttr(cloudSyncAddress, "description", "acctest"),
			},
			{
				Config: testAccCloudSync(name, `
  transfer_mode   = "SYNC"
  description     = ""
  enabled         = false
  schedule_minute = "30"
  schedule_hour   = "*/6"
  schedule_dow    = "1-5"
  attributes_json = jsonencode({ bucket = "acctest2", folder = "", storage_class = "STANDARD_IA" })`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: inPlace, PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(cloudSyncAddress, "description", ""),
					resource.TestCheckResourceAttr(cloudSyncAddress, "enabled", "false"),
					resource.TestCheckResourceAttr(cloudSyncAddress, "schedule_hour", "*/6"),
					resource.TestCheckResourceAttr(cloudSyncAddress, "attributes_json", `{"bucket":"acctest2","folder":"","storage_class":"STANDARD_IA"}`),
				),
			},
		},
	})
}

func TestAccCloudSync_disappears(t *testing.T) {
	name := fmt.Sprintf("tf-acc-cs-%d", acctest.ShortSuffix())

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckCloudSyncDestroy,
		Steps: []resource.TestStep{{
			Config: testAccCloudSync(name, `
  transfer_mode   = "COPY"
  attributes_json = jsonencode({ bucket = "acctest", folder = "" })`),
			Check: testAccS3Record(cloudSyncAddress, func(c *wsclient.Client, id int) error {
				ctx, cancel := acctest.Ctx()
				defer cancel()
				return c.DeleteCloudSync(ctx, id)
			}),
			ExpectNonEmptyPlan: true,
		}},
	})
}

func testAccCheckCloudSyncDestroy(s *terraform.State) error {
	return testAccS3Record(cloudSyncAddress, func(c *wsclient.Client, id int) error {
		ctx, cancel := acctest.Ctx()
		defer cancel()
		return testAccS3Gone(c.GetCloudSync(ctx, id))
	})(s)
}
