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

const s3BucketAddress = "truenas_s3_bucket.test"

// testAccS3Bucket is a bucket whose dataset TrueNAS creates.
func testAccS3Bucket(name, extra string) string {
	return testAccS3User(name) + fmt.Sprintf(`
resource "truenas_s3_bucket" "test" {
  name    = %q
  dataset = "%s/%s"
  owner   = truenas_user.s3.username
%s
}
`, name, testAccDatasetPool(), name, extra)
}

func TestAccS3Bucket_basic(t *testing.T) {
	name := fmt.Sprintf("tf-acc-s3b-%d", acctest.ShortSuffix())

	testAccS3Case(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckS3BucketDestroy,
		Steps: []resource.TestStep{
			{
				Config:           testAccS3Bucket(name, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(s3BucketAddress, "name", name),
					resource.TestCheckResourceAttr(s3BucketAddress, "owner", name),
					resource.TestCheckResourceAttr(s3BucketAddress, "layout", "BUCKET"),
					resource.TestCheckResourceAttr(s3BucketAddress, "grants.#", "0"),
					resource.TestCheckResourceAttr(s3BucketAddress, "permissions_model", "S3"),
					resource.TestCheckResourceAttr(s3BucketAddress, "object_ownership", "BUCKET_OWNER_ENFORCED"),
					resource.TestCheckResourceAttr(s3BucketAddress, "versioning", "OFF"),
					resource.TestCheckNoResourceAttr(s3BucketAddress, "audit"),
				),
			},
			{
				ResourceName:      s3BucketAddress,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

// The bucket goes through every permissions model in place. Moving it to
// MULTIPROTOCOL changes the object ownership on the server, which the plan
// has to know beforehand.
func TestAccS3Bucket_update(t *testing.T) {
	name := fmt.Sprintf("tf-acc-s3b-%d", acctest.ShortSuffix())
	inPlace := []plancheck.PlanCheck{
		plancheck.ExpectResourceAction(s3BucketAddress, plancheck.ResourceActionUpdate),
	}

	testAccS3Case(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckS3BucketDestroy,
		Steps: []resource.TestStep{
			{Config: testAccS3Bucket(name, ""), ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
			{
				Config: testAccS3Bucket(name, `
  enabled        = false
  multipart_etag = "COMPOSITE"
  grants = [
    { principal_type = "USER", xid = truenas_user.s3.uid, access = "READWRITE" },
    { principal_type = "EVERYONE", access = "READONLY" },
  ]
`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             inPlace,
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(s3BucketAddress, "enabled", "false"),
					resource.TestCheckResourceAttr(s3BucketAddress, "multipart_etag", "COMPOSITE"),
					resource.TestCheckResourceAttr(s3BucketAddress, "grants.#", "2"),
					resource.TestCheckTypeSetElemNestedAttrs(s3BucketAddress, "grants.*", map[string]string{
						"principal_type": "EVERYONE", "access": "READONLY",
					}),
				),
			},
			{
				Config: testAccS3Bucket(name, `  permissions_model = "MULTIPROTOCOL"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             inPlace,
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(s3BucketAddress, "enabled", "true"),
					resource.TestCheckResourceAttr(s3BucketAddress, "grants.#", "0"),
					resource.TestCheckResourceAttr(s3BucketAddress, "object_ownership", "OBJECT_WRITER"),
				),
			},
			{
				Config: testAccS3Bucket(name, `
  permissions_model = "S3"
  object_ownership  = "BUCKET_OWNER_PREFERRED"
`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             inPlace,
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckResourceAttr(s3BucketAddress, "object_ownership", "BUCKET_OWNER_PREFERRED"),
			},
		},
	})
}

// An existing dataset, first with the S3 service off and then served by it.
// The service is left off, as on a fresh server.
func TestAccS3Bucket_datasetLayout(t *testing.T) {
	name := fmt.Sprintf("tf-acc-s3b-%d", acctest.ShortSuffix())
	bucket := testAccS3User(name) + fmt.Sprintf(`
resource "truenas_dataset" "files" {
  pool = %q
  name = %q
}

resource "truenas_s3_bucket" "test" {
  name    = %q
  layout  = "DATASET"
  dataset = truenas_dataset.files.id
  owner   = truenas_user.s3.username
}
`, testAccDatasetPool(), name, name)

	testAccS3Case(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckS3BucketGone,
		Steps: []resource.TestStep{
			{
				Config:           bucket,
				ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(s3BucketAddress, "permissions_model", "MULTIPROTOCOL"),
					resource.TestCheckResourceAttr(s3BucketAddress, "object_ownership", "OBJECT_WRITER"),
				),
			},
			{
				Config:           bucket + testAccS3Service(true),
				ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check:            resource.TestCheckResourceAttr("truenas_service.s3", "state", "RUNNING"),
			},
			{
				Config:           bucket + testAccS3Service(false),
				ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check:            resource.TestCheckResourceAttr("truenas_service.s3", "state", "STOPPED"),
			},
		},
	})
}

// A bucket that names no dataset gets one under the managed root dataset.
func TestAccS3Bucket_managedRootDataset(t *testing.T) {
	name := fmt.Sprintf("tf-acc-s3b-%d", acctest.ShortSuffix())
	root := testAccDatasetPool() + "/" + name
	base := testAccS3User(name) + fmt.Sprintf(`
resource "truenas_dataset" "root" {
  pool = %q
  name = %q
}
`, testAccDatasetPool(), name)

	testAccS3Case(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckS3BucketGone,
		Steps: []resource.TestStep{
			{
				Config: base + fmt.Sprintf(`
resource "truenas_s3_config" "test" {
  managed_root_dataset = truenas_dataset.root.id
}

resource "truenas_s3_bucket" "test" {
  name  = %q
  owner = truenas_user.s3.username

  depends_on = [truenas_s3_config.test]
}
`, name),
				ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check:            resource.TestCheckResourceAttr(s3BucketAddress, "dataset", root+"/"+name),
			},
			{
				// The bucket is gone and its dataset is still there. It has to
				// go before Terraform can delete the one above it.
				Config:           base + s3ConfigDefaults,
				ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check:            func(*terraform.State) error { return testAccRemoveS3Dataset(root + "/" + name) },
			},
		},
	})
}

func TestAccS3Bucket_disappears(t *testing.T) {
	name := fmt.Sprintf("tf-acc-s3b-%d", acctest.ShortSuffix())

	testAccS3Case(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckS3BucketDestroy,
		Steps: []resource.TestStep{
			{Config: testAccS3Bucket(name, ""), ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
			{
				Config: testAccS3Bucket(name, ""),
				Check: testAccS3Record(s3BucketAddress, func(c *wsclient.Client, id int) error {
					ctx, cancel := acctest.Ctx()
					defer cancel()
					return c.DeleteS3Bucket(ctx, id)
				}),
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

// testAccCheckS3BucketGone checks that the bucket is no longer served.
func testAccCheckS3BucketGone(s *terraform.State) error {
	return testAccS3Record(s3BucketAddress, func(c *wsclient.Client, id int) error {
		ctx, cancel := acctest.Ctx()
		defer cancel()
		return testAccS3Gone(c.GetS3Bucket(ctx, id))
	})(s)
}

// testAccCheckS3BucketDestroy also checks that the dataset outlived the
// bucket, as the documentation promises, and then removes it.
func testAccCheckS3BucketDestroy(s *terraform.State) error {
	if err := testAccCheckS3BucketGone(s); err != nil {
		return err
	}
	rs, ok := s.RootModule().Resources[s3BucketAddress]
	if !ok {
		return nil
	}
	return testAccRemoveS3Dataset(rs.Primary.Attributes["dataset"])
}

func testAccRemoveS3Dataset(id string) error {
	c, err := acctest.Client()
	if err != nil {
		return fmt.Errorf("building API client: %w", err)
	}
	ctx, cancel := acctest.Ctx()
	defer cancel()
	if _, err := c.GetDataset(ctx, id); err != nil {
		return fmt.Errorf("the dataset %s did not outlive its bucket: %w", id, err)
	}
	return c.DeleteDataset(ctx, id)
}
