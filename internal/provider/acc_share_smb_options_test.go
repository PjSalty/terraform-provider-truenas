package provider

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/PjSalty/terraform-provider-truenas/internal/types"
	"github.com/PjSalty/terraform-provider-truenas/internal/wsclient"
)

// TestAccShareSMBResource_options covers the purpose-specific options block.
//
// The plan-empty gate is the point of this test. Every options attribute is
// Optional+Computed, and TrueNAS fills the rest of the purpose's union member
// with its own defaults on create. If those come back into state as diffable
// changes, every subsequent plan shows a phantom diff on a share nobody
// touched, which is worse than the missing feature was.
func TestAccShareSMBResource_options(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip(skipMsg)
	}
	ds := randomName("acctestsmbopt")
	share := randomName("smboptshare")

	config := func(hosts string) string {
		return fmt.Sprintf(`
resource "truenas_dataset" "smb_opt" {
  pool       = "test"
  name       = %q
  share_type = "SMB"
}

resource "truenas_share_smb" "opt" {
  path    = truenas_dataset.smb_opt.mount_point
  name    = %q
  purpose = "DEFAULT_SHARE"
  enabled = true

  options = {
    hostsallow         = %s
    aapl_name_mangling = true
  }
}
`, ds, share, hosts)
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config(`["10.0.0.0/8"]`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("truenas_share_smb.opt", "options.hostsallow.#", "1"),
					resource.TestCheckResourceAttr("truenas_share_smb.opt", "options.hostsallow.0", "10.0.0.0/8"),
					resource.TestCheckResourceAttr("truenas_share_smb.opt", "options.aapl_name_mangling", "true"),
					// Not set here, so the server default must be readable
					// rather than unknown or missing.
					resource.TestCheckResourceAttrSet("truenas_share_smb.opt", "options.hostsdeny.#"),
				),
			},
			{
				// Changing one option must be an in-place update, not a
				// replacement, and must settle to an empty plan again.
				Config: config(`["10.0.0.0/8", "192.168.0.0/16"]`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("truenas_share_smb.opt", plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				Check: resource.TestCheckResourceAttr("truenas_share_smb.opt", "options.hostsallow.#", "2"),
			},
			{
				ResourceName:      "truenas_share_smb.opt",
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

// TestAccShareSMBResource_external is the case that could not be expressed at
// all before the options block: EXTERNAL_SHARE redirects clients to another
// server, so it needs options.remote_path and the literal path "EXTERNAL".
func TestAccShareSMBResource_external(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip(skipMsg)
	}
	share := randomName("smbext")

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
resource "truenas_share_smb" "ext" {
  path    = "EXTERNAL"
  name    = %q
  purpose = "EXTERNAL_SHARE"

  options = {
    remote_path = ["fileserver.example.com\\archive"]
  }
}
`, share),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("truenas_share_smb.ext", "purpose", "EXTERNAL_SHARE"),
					resource.TestCheckResourceAttr("truenas_share_smb.ext", "options.remote_path.#", "1"),
					resource.TestCheckResourceAttr("truenas_share_smb.ext", "options.remote_path.0", `fileserver.example.com\archive`),
				),
			},
			{
				ResourceName:      "truenas_share_smb.ext",
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

// TestAccShareSMBResource_timemachine exercises a purpose whose options are a
// different union member, so a field accepted here would be rejected on the
// DEFAULT_SHARE above.
//
// TIMEMACHINE_SHARE also needs aapl_extensions on the global SMB config, and
// without it the create fails with an EINVAL that names `purpose` rather than
// the setting it actually wants. The dependency is declared here for the same
// reason it is documented: it is not discoverable from the share alone.
func TestAccShareSMBResource_timemachine(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip(skipMsg)
	}
	ds := randomName("acctestsmbtm")
	share := randomName("smbtm")

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
resource "truenas_smb_config" "aapl" {
  aapl_extensions = true
}

resource "truenas_dataset" "smb_tm" {
  pool       = "test"
  name       = %q
  share_type = "SMB"
}

resource "truenas_share_smb" "tm" {
  depends_on = [truenas_smb_config.aapl]

  path    = truenas_dataset.smb_tm.mount_point
  name    = %q
  purpose = "TIMEMACHINE_SHARE"

  options = {
    auto_snapshot         = true
    auto_dataset_creation = true
    dataset_naming_schema = "%%D/%%U"
  }
}
`, ds, share),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("truenas_share_smb.tm", "options.auto_snapshot", "true"),
					resource.TestCheckResourceAttr("truenas_share_smb.tm", "options.auto_dataset_creation", "true"),
					resource.TestCheckResourceAttr("truenas_share_smb.tm", "options.dataset_naming_schema", "%D/%U"),
					// vuid belongs to this purpose and is server-assigned.
					resource.TestCheckResourceAttrSet("truenas_share_smb.tm", "options.vuid"),
				),
			},
		},
	})
}

func testAccSMBShareWithPurpose(name, arguments string) string {
	return fmt.Sprintf(`
resource "truenas_dataset" "test" {
  pool = "test"
  name = %[1]q
}

resource "truenas_share_smb" "test" {
  path = truenas_dataset.test.mount_point
  name = %[1]q
%[2]s
}
`, name, arguments)
}

// Every purpose takes other options. The ones that both have stay, such as the
// list of hosts; the others must not be sent along.
func TestAccShareSMBResource_purposeChanged(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip(skipMsg)
	}
	const share = "truenas_share_smb.test"
	name := randomName("acctestpurpose")
	inPlace := []plancheck.PlanCheck{plancheck.ExpectResourceAction(share, plancheck.ResourceActionUpdate)}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				// Without a purpose, the options are those of DEFAULT_SHARE.
				Config: testAccSMBShareWithPurpose(name, `  options = { hostsallow = ["10.0.0.0/8"] }`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckResourceAttr(share, "purpose", "DEFAULT_SHARE"),
			},
			{
				Config: testAccSMBShareWithPurpose(name, `  purpose = "PRIVATE_DATASETS_SHARE"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             inPlace,
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(share, "options.hostsallow.0", "10.0.0.0/8"),
					resource.TestCheckResourceAttr(share, "options.auto_quota", "0"),
				),
			},
			{
				Config: testAccSMBShareWithPurpose(name, `  purpose = "TIME_LOCKED_SHARE"
  options = { grace_period = 120 }`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             inPlace,
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(share, "options.hostsallow.0", "10.0.0.0/8"),
					resource.TestCheckResourceAttr(share, "options.grace_period", "120"),
					resource.TestCheckNoResourceAttr(share, "options.auto_quota"),
				),
			},
		},
	})
}

// The settings that only a LEGACY_SHARE has are not arguments. An update must
// leave them as they are.
func TestAccShareSMBResource_legacySettingsStay(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip(skipMsg)
	}
	const share = "truenas_share_smb.test"
	name := randomName("acctestlegacy")
	withShare := func(use func(context.Context, *wsclient.Client, int) error) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			c, err := testAccClient()
			if err != nil {
				return err
			}
			id, err := strconv.Atoi(s.RootModule().Resources[share].Primary.ID)
			if err != nil {
				return err
			}
			ctx, cancel := testAccCtx()
			defer cancel()
			return use(ctx, c, id)
		}
	}
	settingsStay := withShare(func(ctx context.Context, c *wsclient.Client, id int) error {
		got, err := c.GetSMBShare(ctx, id)
		if err != nil {
			return err
		}
		if o := got.Options; o.RecycleBin == nil || !*o.RecycleBin || o.ShadowCopy == nil || *o.ShadowCopy {
			return errors.New("the update reset recyclebin or shadowcopy")
		}
		return nil
	})
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccSMBShareWithPurpose(name, `  purpose = "LEGACY_SHARE"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: withShare(func(ctx context.Context, c *wsclient.Client, id int) error {
					on, off := true, false
					_, err := c.UpdateSMBShare(ctx, id, &types.SMBShareUpdateRequest{
						Purpose: "LEGACY_SHARE",
						Options: &types.SMBShareOptions{SMBLegacyOptions: types.SMBLegacyOptions{RecycleBin: &on, ShadowCopy: &off}},
					})
					return err
				}),
			},
			{
				Config: testAccSMBShareWithPurpose(name, `  purpose = "LEGACY_SHARE"
  comment = "acctest"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: settingsStay,
			},
			{
				Config: testAccSMBShareWithPurpose(name, `  purpose = "LEGACY_SHARE"
  comment = "acctest"
  options = { hostsallow = ["10.0.0.0/8"] }`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: settingsStay,
			},
		},
	})
}
