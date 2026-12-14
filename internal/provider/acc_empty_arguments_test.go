package provider

import (
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// An argument that was set is emptied, or taken out of the configuration where
// TrueNAS has no value of its own for it. The plan after the apply reads the
// server, so a value that stayed there shows up as a change.
func TestAccUpdate_emptiesArguments(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip(skipMsg)
	}
	name := fmt.Sprintf("acctempty%d", shortSuffix())
	dataset := func(shareType string) string {
		return fmt.Sprintf(`
resource "truenas_dataset" "share" {
  pool       = "test"
  name       = %q
  share_type = %q
}
`, name+"share", shareType)
	}

	for _, tc := range []struct {
		kind         string
		others       string // what the resource needs
		stay         string // arguments of both steps
		set, emptied string
	}{
		{"cronjob", "", `
  user            = "root"
  command         = "/bin/true"
  enabled         = false
  schedule_minute = "0"`,
			`description = "text"`, `description = ""`},
		{"init_script", "", `
  type    = "COMMAND"
  command = "/bin/true"
  when    = "POSTINIT"
  enabled = false`,
			`comment = "text"`, `comment = ""`},
		{"iscsi_extent", iscsiExtentBackingZvol(name + "zvol"), fmt.Sprintf(`
  name = %q
  type = "DISK"
  disk = "zvol/test/${truenas_zvol.backing.name}"`, name),
			`comment = "text"`, `comment = ""`},
		{"iscsi_initiator", "", `
  initiators = []`,
			`comment = "text"`, `comment = ""`},
		{"iscsi_portal", "", `
  listen = [{ ip = "0.0.0.0" }]`,
			`comment = "text"`, `comment = ""`},
		{"iscsi_target", "", fmt.Sprintf(`
  name = %q`, name),
			fmt.Sprintf(`alias = %q`, name), `alias = ""`},
		{"rsync_task", "", `
  path         = "/mnt/test"
  user         = "root"
  mode         = "MODULE"
  remotemodule = "acctest"
  remotehost   = "localhost"
  enabled      = false`,
			`desc = "text"`, `desc = ""`},
		{"share_nfs", dataset("GENERIC"), `
  path = truenas_dataset.share.mount_point`, `
  comment       = "text"
  maproot_user  = "root"
  maproot_group = "root"`, `
  comment       = ""
  maproot_user  = ""
  maproot_group = ""`},
		{"share_smb", dataset("SMB"), fmt.Sprintf(`
  path = truenas_dataset.share.mount_point
  name = %q`, name),
			`comment = "text"`, `comment = ""`},
		{"static_route", "", `
  destination = "198.51.100.0/24"
  gateway     = "192.0.2.1"`,
			`description = "text"`, `description = ""`},
		{"tunable", "", `
  type    = "SYSCTL"
  var     = "kernel.acct"
  value   = "0"
  enabled = false`,
			`comment = "text"`, `comment = ""`},
		{"zvol", "", fmt.Sprintf(`
  pool    = "test"
  name    = %q
  volsize = 16777216`, name),
			`comments = "text"`, `comments = ""`},
		{"dataset", "", fmt.Sprintf(`
  pool = "test"
  name = %q`, name), `
  comments = "text"
  quota    = 1073741824
  refquota = 1073741824`, `
  comments = ""
  quota    = 0
  refquota = 0`},
		{"kerberos_realm", "", fmt.Sprintf(`
  realm = "%s.EXAMPLE.COM"`, name),
			`primary_kdc = "kdc.example.com"`, ``},
		{"nvmet_subsys", "", fmt.Sprintf(`
  name = %q`, name), `
  qid_max   = 16
  pi_enable = false`, ``},
		{"nvmet_port", "", fmt.Sprintf(`
  addr_trtype  = "TCP"
  addr_traddr  = "127.0.0.1"
  addr_trsvcid = %d`, 20000+shortSuffix()%10000), `
  inline_data_size = 8192
  max_queue_size   = 64
  pi_enable        = false`, ``},
		{"nvmet_host", "", fmt.Sprintf(`
  hostnqn     = "nqn.2014-08.org.nvmexpress:%s"
  dhchap_hash = "SHA-256"`, name), fmt.Sprintf(`
  dhchap_key      = %q
  dhchap_ctrl_key = %q
  dhchap_dhgroup  = "2048-BIT"`, dhchapKey1, dhchapKey2), ``},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			config := func(arguments string) string {
				return fmt.Sprintf("%s\nresource \"truenas_%s\" \"test\" {%s\n%s\n}\n", tc.others, tc.kind, tc.stay, arguments)
			}
			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t) },
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{
					{
						Config: config(tc.set),
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
						},
					},
					{
						Config: config(tc.emptied),
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply: []plancheck.PlanCheck{
								plancheck.ExpectResourceAction("truenas_"+tc.kind+".test", plancheck.ResourceActionUpdate),
							},
							PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
						},
					},
				},
			})
		})
	}
}
