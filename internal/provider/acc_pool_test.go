package provider

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	truenas "github.com/PjSalty/terraform-provider-truenas/internal/types"
	"github.com/PjSalty/terraform-provider-truenas/internal/wsclient"
)

// The pool tests create pools of their own and wipe the disks they use. They
// run only on disks named in TRUENAS_TEST_POOL_DISKS, and never touch the pool
// the other tests work in.

const poolAddress = "truenas_pool.test"

// testAccPoolTopology returns a mirror of the two disks the tests may wipe.
// TRUENAS_TEST_POOL_DISKS has their serial numbers, because the names can
// change at every boot.
func testAccPoolTopology(t *testing.T) string {
	t.Helper()
	if os.Getenv("TF_ACC") == "" {
		t.Skip(skipMsg)
	}
	spare := os.Getenv("TRUENAS_TEST_POOL_DISKS")
	if spare == "" {
		t.Skip("TRUENAS_TEST_POOL_DISKS is not set, and these tests wipe the disks it names")
	}
	// A disk without a serial number must not match an empty one here.
	serials := strings.Split(spare, ",")
	if len(serials) != 2 || serials[0] == "" || serials[1] == "" || serials[0] == serials[1] {
		t.Fatalf("TRUENAS_TEST_POOL_DISKS is %q, want two different serial numbers like spare1,spare2", spare)
	}
	testAccPreCheck(t)
	c, err := testAccClient()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := testAccCtx()
	defer cancel()
	disks, err := c.ListDisks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, serial := range serials {
		for _, d := range disks {
			if d.Serial == serial {
				names = append(names, d.Name)
			}
		}
	}
	if len(names) != 2 {
		t.Fatalf("TrueNAS has the disks %q for the serial numbers %q, want one for each", names, serials)
	}
	return fmt.Sprintf(`{"data":[{"type":"MIRROR","disks":[%q,%q]}]}`, names[0], names[1])
}

// testAccPoolConfig is a pool with the given arguments besides its name.
func testAccPoolConfig(name, topology, arguments string) string {
	return fmt.Sprintf(`
resource "truenas_pool" "test" {
  name          = %q
  topology_json = %q
%s
}
`, name, topology, arguments)
}

// testAccPoolDestroyed checks that the pool of the test is gone.
func testAccPoolDestroyed(name string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		c, err := testAccClient()
		if err != nil {
			return err
		}
		ctx, cancel := testAccCtx()
		defer cancel()
		if _, err := c.GetPoolByName(ctx, name); !wsclient.IsNotFound(err) {
			return fmt.Errorf("pool %q is still there: %w", name, err)
		}
		return nil
	}
}

// A new pool, with the scrub task TrueNAS creates with it taken over.
func TestAccPoolResource_basic(t *testing.T) {
	topology := testAccPoolTopology(t)
	name := fmt.Sprintf("tfaccpool%d", shortSuffix())
	config := testAccPoolConfig(name, topology, "") + `
resource "truenas_scrub_task" "test" {
  pool      = tonumber(truenas_pool.test.id)
  threshold = 14
}

data "truenas_pool" "test" {
  name = truenas_pool.test.name
}
`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccPoolDestroyed(name),
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(poolAddress, "path", "/mnt/"+name),
					resource.TestCheckResourceAttr(poolAddress, "status", "ONLINE"),
					resource.TestCheckResourceAttr(poolAddress, "healthy", "true"),
					resource.TestCheckResourceAttrPair("data.truenas_pool.test", "id", poolAddress, "id"),
					resource.TestCheckResourceAttr("truenas_scrub_task.test", "pool_name", name),
					resource.TestCheckResourceAttr("truenas_scrub_task.test", "threshold", "14"),
				),
			},
			{
				ResourceName:            poolAddress,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"topology_json"},
			},
		},
	})
}

// An encrypted pool. A changed argument that TrueNAS only uses for a new pool
// is saved, and the pool stays.
func TestAccPoolResource_update(t *testing.T) {
	topology := testAccPoolTopology(t)
	name := fmt.Sprintf("tfaccpool%d", shortSuffix())
	const encryption = `
  encryption              = true
  encryption_options_json = jsonencode({ passphrase = "acctest-passphrase" })`
	var guid string
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccPoolDestroyed(name),
		Steps: []resource.TestStep{
			{
				Config: testAccPoolConfig(name, topology, encryption),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckResourceAttrWith(poolAddress, "guid", func(v string) error { guid = v; return nil }),
			},
			{
				Config: testAccPoolConfig(name, topology, encryption+`
  checksum = "SHA256"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(poolAddress, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPtr(poolAddress, "guid", &guid),
					resource.TestCheckResourceAttr(poolAddress, "checksum", "SHA256"),
				),
			},
		},
	})
}

// A pool that was there before Terraform. The first apply after the import
// must keep it: a replacement destroys all data.
func TestAccPoolResource_adopt(t *testing.T) {
	topology := testAccPoolTopology(t)
	name := fmt.Sprintf("tfaccpool%d", shortSuffix())
	c, err := testAccClient()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	pool, err := c.CreatePool(ctx, &truenas.PoolCreateRequest{Name: name, Topology: []byte(topology)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// Gone already, unless a step failed before the test could destroy it.
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		if _, err := c.GetPool(ctx, pool.ID); wsclient.IsNotFound(err) {
			return
		}
		if err := c.ExportPool(ctx, pool.ID, &truenas.PoolExportRequest{Cascade: true, Destroy: true}); err != nil {
			t.Errorf("destroying the pool: %s", err)
		}
	})

	config := testAccPoolConfig(name, topology, `
  checksum                = "SHA256"
  allow_duplicate_serials = true`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccPoolDestroyed(name),
		Steps: []resource.TestStep{
			{
				Config:             config,
				ResourceName:       poolAddress,
				ImportState:        true,
				ImportStateId:      strconv.Itoa(pool.ID),
				ImportStatePersist: true,
			},
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(poolAddress, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(poolAddress, "guid", pool.GUID),
					resource.TestCheckResourceAttr(poolAddress, "topology_json", topology),
				),
			},
		},
	})
}

// A pool destroyed outside Terraform is planned as a new one.
func TestAccPoolResource_disappears(t *testing.T) {
	topology := testAccPoolTopology(t)
	name := fmt.Sprintf("tfaccpool%d", shortSuffix())
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccPoolDestroyed(name),
		Steps: []resource.TestStep{
			{
				Config: testAccPoolConfig(name, topology, ""),
				Check: func(s *terraform.State) error {
					id, err := strconv.Atoi(s.RootModule().Resources[poolAddress].Primary.ID)
					if err != nil {
						return err
					}
					c, err := testAccClient()
					if err != nil {
						return err
					}
					ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
					defer cancel()
					return c.ExportPool(ctx, id, &truenas.PoolExportRequest{Cascade: true, Destroy: true})
				},
				ExpectNonEmptyPlan: true,
			},
		},
	})
}
