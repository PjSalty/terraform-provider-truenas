package provider

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// testAccCheckMember checks on the server whether the test account is in a
// builtin group. State does not show the groups TrueNAS adds by itself.
func testAccCheckMember(group string, want bool) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources["truenas_user.test"]
		if !ok {
			return fmt.Errorf("truenas_user.test is not in state")
		}
		id, err := strconv.Atoi(rs.Primary.ID)
		if err != nil {
			return err
		}
		c, err := testAccClient()
		if err != nil {
			return err
		}
		ctx, cancel := testAccCtx()
		defer cancel()
		groups, err := c.ListLocalGroups(ctx, []string{group})
		if err != nil {
			return err
		}
		if len(groups) != 1 {
			return fmt.Errorf("the server has %d groups called %s", len(groups), group)
		}
		user, err := c.GetUser(ctx, id)
		if err != nil {
			return err
		}
		if got := slices.Contains(user.Groups, groups[0].ID); got != want {
			return fmt.Errorf("membership of %s is %t, want %t", group, got, want)
		}
		return nil
	}
}

func testAccUserGroupsConfig(username, extra string) string {
	return fmt.Sprintf(`
resource "truenas_group" "a" {
  name = "%[1]sa"
}

resource "truenas_group" "b" {
  name = "%[1]sb"
}

resource "truenas_user" "test" {
  username  = %[1]q
  full_name = "Groups"
  password  = "changeme-acctest"
%[2]s
}
`, username, extra)
}

// An SMB account gets builtin_users from TrueNAS. It keeps that group while
// the configured groups come and go, and Terraform plans nothing about it.
func TestAccUserResource_smbGroups(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip(skipMsg)
	}
	username := fmt.Sprintf("acctsg%d", pidSuffix())
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccUserGroupsConfig(username, `  smb = true`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("truenas_user.test", "groups.#", "0"),
					testAccCheckMember("builtin_users", true),
				),
			},
			{
				ResourceName:            "truenas_user.test",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"password", "group_create"},
			},
			{
				Config: testAccUserGroupsConfig(username, `
  smb    = true
  groups = [tonumber(truenas_group.a.id), tonumber(truenas_group.b.id)]`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("truenas_user.test", "groups.#", "2"),
					testAccCheckMember("builtin_users", true),
				),
			},
			{
				Config: testAccUserGroupsConfig(username, `
  smb    = true
  groups = []`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("truenas_user.test", "groups.#", "0"),
					testAccCheckMember("builtin_users", true),
				),
			},
			{
				Config: testAccUserGroupsConfig(username, `  smb = false`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: testAccCheckMember("builtin_users", false),
			},
		},
	})
}

// The same for a WebShare account, whose group arrived with TrueNAS 27.0.
func TestAccUserResource_webshareGroup(t *testing.T) {
	username := fmt.Sprintf("acctwg%d", pidSuffix())
	testAccNewIn27(t, "truenas_user.test", "webshare", "true",
		testAccUserGroupsConfig(username, `  webshare = true`))
}

// What leaves the configuration leaves the account: its groups, its email
// address and its SSH key.
func TestAccUserResource_clearValues(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip(skipMsg)
	}
	username := fmt.Sprintf("acctcv%d", pidSuffix())
	home := fmt.Sprintf(`
resource "truenas_dataset" "home" {
  pool = "test"
  name = %q
}
`, "tf-acc-"+username)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: home + testAccUserGroupsConfig(username, `
  home      = truenas_dataset.home.mount_point
  groups    = [tonumber(truenas_group.a.id)]
  email     = "acctest@example.com"
  sshpubkey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA acctest"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("truenas_user.test", "groups.#", "1"),
					resource.TestCheckResourceAttr("truenas_user.test", "email", "acctest@example.com"),
				),
			},
			{
				Config: home + testAccUserGroupsConfig(username, `  home = truenas_dataset.home.mount_point`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("truenas_user.test", "groups.#", "0"),
					resource.TestCheckResourceAttr("truenas_user.test", "email", ""),
					resource.TestCheckResourceAttr("truenas_user.test", "sshpubkey", ""),
				),
			},
		},
	})
}
