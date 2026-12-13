package resources_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"

	truenas "github.com/PjSalty/terraform-provider-truenas/internal/types"
)

const dockerConfigAddress = "truenas_docker_config.test"

// testAccDockerUnused skips on a TrueNAS that runs apps, because these tests
// take the pool away from them. Otherwise it puts every setting back after the
// test. The ix-apps dataset that TrueNAS creates on the test pool stays.
func testAccDockerUnused(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	ws := testAccAppWSClient(t)
	before, err := ws.GetDockerConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if before.Pool != nil {
		t.Skipf("apps run on pool %q of this TrueNAS, and this test would stop them", *before.Pool)
	}
	t.Cleanup(func() {
		_, err := ws.UpdateDockerConfig(ctx, &truenas.DockerConfigUpdateRequest{
			Pool:               truenas.Null[string](),
			EnableImageUpdates: &before.EnableImageUpdates,
			AddressPools:       before.AddressPools,
			CIDRv6:             &before.CIDRv6,
			RegistryMirrors:    append([]truenas.DockerRegistryMirror{}, before.RegistryMirrors...),
		})
		if err != nil {
			t.Errorf("putting the docker settings back: %v", err)
		}
	})
}

// testAccDockerConfig is a configuration that names every setting. The first
// address range is the one of a new TrueNAS unless the test changes it.
func testAccDockerConfig(pool, addresses, mirrors string) string {
	return fmt.Sprintf(`
resource "truenas_docker_config" "test" {
  pool                 = %q
  enable_image_updates = false
  cidr_v6              = "fdd0::/64"
  address_pools = [
    { base = %q, size = 24 },
    { base = "fdd0::/48", size = 64 },
  ]
  registry_mirrors = [%s]
}
`, pool, addresses, mirrors)
}

const testAccDockerDefaultAddresses = "172.17.0.0/12"

// Without a pool docker does not run, and every other setting can still be
// stored.
func TestAccDockerConfig_basic(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t); testAccDockerUnused(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				// Written the way TrueNAS writes URLs, and with the insecure
				// mirror first as 25.10 returns it, so that the import below
				// finds the same list.
				Config: testAccDockerConfig("", testAccDockerDefaultAddresses, `
    { url = "http://registry.lan.example.com:5000/", insecure = true },
    { url = "https://mirror.example.com/" },
  `),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(dockerConfigAddress, "pool", ""),
					resource.TestCheckResourceAttr(dockerConfigAddress, "enable_image_updates", "false"),
					resource.TestCheckResourceAttr(dockerConfigAddress, "address_pools.#", "2"),
					resource.TestCheckResourceAttr(dockerConfigAddress, "registry_mirrors.0.insecure", "true"),
				),
			},
			{
				ResourceName:      dockerConfigAddress,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateId:     "docker_config",
			},
			{
				// Another order, and URLs that TrueNAS writes differently.
				Config: testAccDockerConfig("", testAccDockerDefaultAddresses, `
    { url = "https://Mirror.example.com:443" },
    { url = "http://registry.lan.example.com:5000", insecure = true },
    { url = "https://second.example.com/v2", insecure = true },
  `),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(dockerConfigAddress, "registry_mirrors.0.url", "https://Mirror.example.com:443"),
					resource.TestCheckResourceAttr(dockerConfigAddress, "registry_mirrors.#", "3"),
				),
			},
			{
				Config: testAccDockerConfig("", testAccDockerDefaultAddresses, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckResourceAttr(dockerConfigAddress, "registry_mirrors.#", "0"),
			},
		},
	})
}

// With a pool docker runs, so every step here restarts it for real.
func TestAccDockerConfig_update(t *testing.T) {
	pool := testAccDatasetPool()
	const mirror = `{ url = "https://mirror.example.com" }`

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t); testAccDockerUnused(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccDockerConfig(pool, testAccDockerDefaultAddresses, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckResourceAttr(dockerConfigAddress, "pool", pool),
			},
			{
				Config: testAccDockerConfig(pool, "172.20.0.0/16", mirror),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(dockerConfigAddress, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(dockerConfigAddress, "pool", pool),
					resource.TestCheckResourceAttr(dockerConfigAddress, "address_pools.0.base", "172.20.0.0/16"),
					resource.TestCheckResourceAttr(dockerConfigAddress, "registry_mirrors.#", "1"),
				),
			},
			{
				Config: testAccDockerConfig("", testAccDockerDefaultAddresses, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(dockerConfigAddress, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckResourceAttr(dockerConfigAddress, "pool", ""),
			},
		},
	})
}
