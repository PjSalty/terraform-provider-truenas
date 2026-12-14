package provider

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	truenas "github.com/PjSalty/terraform-provider-truenas/internal/types"
	"github.com/PjSalty/terraform-provider-truenas/internal/wsclient"
)

const interfaceAddress = "truenas_network_interface.test"

// testAccInterfaces returns the name of the interface that leads to the API,
// and of the spare one the tests may change. TRUENAS_TEST_IFACE has the name or
// the MAC address of the spare one.
//
// TrueNAS runs DHCP on every interface until the first one is saved. From then
// on it configures only saved ones, so the interface that leads to the API is
// saved first. Without that the first test cuts itself off.
func testAccInterfaces(t *testing.T) (api, spare string) {
	t.Helper()
	if os.Getenv("TF_ACC") == "" {
		t.Skip(skipMsg)
	}
	want := os.Getenv("TRUENAS_TEST_IFACE")
	if want == "" {
		t.Skip("TRUENAS_TEST_IFACE does not name a spare network interface, and these tests reconfigure it")
	}
	testAccPreCheck(t)

	var all []struct {
		truenas.NetworkInterface
		State struct {
			LinkAddress string `json:"link_address"`
		} `json:"state"`
	}
	var current *truenas.NetworkInterface
	if err := testAccInterfaceRead("interface.query", &all); err != nil {
		t.Fatal(err)
	}
	if err := testAccInterfaceRead("interface.websocket_interface", &current); err != nil {
		t.Fatal(err)
	}
	if current == nil {
		t.Fatal("TrueNAS does not say which interface leads to its API")
	}
	// Until the first one is saved, TrueNAS reports DHCP on all of them. After
	// that only one can have it.
	unsaved := false
	for _, i := range all {
		if i.Name == want || strings.EqualFold(i.State.LinkAddress, want) {
			spare, unsaved = i.Name, i.IPv4DHCP
		}
	}
	if spare == "" || spare == current.Name {
		t.Fatalf("TRUENAS_TEST_IFACE=%s is the interface %q and the API is on %q, want another one", want, spare, current.Name)
	}
	if unsaved {
		c, err := testAccClient()
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := testAccCtx()
		defer cancel()
		dhcp, auto := true, false
		if _, err := c.UpdateInterface(ctx, current.Name, &truenas.NetworkInterfaceUpdateRequest{IPv4DHCP: &dhcp, IPv6Auto: &auto}, true); err != nil {
			t.Fatalf("saving DHCP on %s, which leads to the API: %s", current.Name, err)
		}
	}
	return current.Name, spare
}

// testAccInterfaceRead calls a method that takes no arguments.
func testAccInterfaceRead(method string, into any) error {
	c, err := testAccClient()
	if err != nil {
		return err
	}
	ctx, cancel := testAccCtx()
	defer cancel()
	result, err := c.Call(ctx, method, nil, wsclient.CallOptions{Read: true, Idempotent: true})
	if err != nil {
		return fmt.Errorf("%s: %w", method, err)
	}
	if err := json.Unmarshal(result, into); err != nil {
		return fmt.Errorf("%s answered %s: %w", method, result, err)
	}
	return nil
}

// testAccInterfacesSettled checks that no change is left staged, and that
// TrueNAS does not wait for a confirmation before it keeps the last one.
func testAccInterfacesSettled(*terraform.State) error {
	var pending bool
	var waiting *int
	if err := testAccInterfaceRead("interface.has_pending_changes", &pending); err != nil {
		return err
	}
	if err := testAccInterfaceRead("interface.checkin_waiting", &waiting); err != nil {
		return err
	}
	if pending || waiting != nil {
		return fmt.Errorf("changes are left staged: %v, waiting for a confirmation: %v", pending, waiting != nil)
	}
	return nil
}

// testAccInterfaceDestroyed checks that no interface of the test is left. A
// physical one stays, because it is hardware.
func testAccInterfaceDestroyed(s *terraform.State) error {
	c, err := testAccClient()
	if err != nil {
		return err
	}
	ctx, cancel := testAccCtx()
	defer cancel()
	for address, r := range s.RootModule().Resources {
		if r.Type != "truenas_network_interface" || r.Primary.Attributes["type"] == "PHYSICAL" {
			continue
		}
		if _, err := c.GetInterface(ctx, r.Primary.ID); !wsclient.IsNotFound(err) {
			return fmt.Errorf("%s: interface %s is still there: %w", address, r.Primary.ID, err)
		}
	}
	return testAccInterfacesSettled(s)
}

// testAccResetInterface removes the settings of a physical interface after the
// test. Destroying the resource leaves them, and an interface with settings
// cannot become a port of a link aggregation.
func testAccResetInterface(t *testing.T, name string) {
	t.Helper()
	t.Cleanup(func() {
		c, err := testAccClient()
		if err != nil {
			t.Error(err)
			return
		}
		ctx, cancel := testAccCtx()
		defer cancel()
		if err := c.DeleteInterface(ctx, name, true); err != nil {
			t.Errorf("removing the settings of %s: %s", name, err)
		}
	})
}

// testAccInterface is an interface with the given type and other arguments.
func testAccInterface(typ, arguments string) string {
	return fmt.Sprintf(`
resource "truenas_network_interface" "test" {
  type = %q
%s
}
`, typ, arguments)
}

// A physical interface is adopted, and destroying the resource leaves it.
func TestAccNetworkInterfaceResource_basic(t *testing.T) {
	_, spare := testAccInterfaces(t)
	testAccResetInterface(t, spare)
	config := testAccInterface("PHYSICAL", fmt.Sprintf(`
  name        = %q
  description = "acctest"
  ipv4_dhcp   = false
  ipv6_auto   = false
  mtu         = 1400
  aliases = [
    { address = "192.0.2.10", netmask = 24 },
    { type = "INET6", address = "2001:db8::10", netmask = 64 },
  ]`, spare))
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccInterfaceDestroyed,
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccInterfacesSettled,
					resource.TestCheckResourceAttr(interfaceAddress, "id", spare),
					resource.TestCheckResourceAttr(interfaceAddress, "aliases.#", "2"),
					resource.TestCheckResourceAttr(interfaceAddress, "aliases.0.type", "INET"),
					resource.TestCheckResourceAttr(interfaceAddress, "aliases.1.address", "2001:db8::10"),
				),
			},
			{
				ResourceName:      interfaceAddress,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				// The first plan after an import changes nothing.
				Config:          config,
				ResourceName:    interfaceAddress,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithID,
			},
		},
	})
}

// Every setting of a physical interface changes in place, and an emptied list
// of addresses removes them.
func TestAccNetworkInterfaceResource_update(t *testing.T) {
	_, spare := testAccInterfaces(t)
	testAccResetInterface(t, spare)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccInterfaceDestroyed,
		Steps: []resource.TestStep{
			{
				Config: testAccInterface("PHYSICAL", fmt.Sprintf(`
  name    = %q
  aliases = [{ address = "192.0.2.10", netmask = 24 }]`, spare)),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckResourceAttr(interfaceAddress, "aliases.0.address", "192.0.2.10"),
			},
			{
				Config: testAccInterface("PHYSICAL", fmt.Sprintf(`
  name        = %q
  description = "acctest"
  mtu         = 1400
  rollback    = false
  aliases = [
    { address = "192.0.2.11", netmask = 25 },
    { address = "198.51.100.11", netmask = 24 },
  ]`, spare)),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(interfaceAddress, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccInterfacesSettled,
					resource.TestCheckResourceAttr(interfaceAddress, "description", "acctest"),
					resource.TestCheckResourceAttr(interfaceAddress, "mtu", "1400"),
					resource.TestCheckResourceAttr(interfaceAddress, "aliases.0.netmask", "25"),
					resource.TestCheckResourceAttr(interfaceAddress, "aliases.1.address", "198.51.100.11"),
				),
			},
			{
				Config: testAccInterface("PHYSICAL", fmt.Sprintf(`
  name        = %q
  description = ""
  aliases     = []`, spare)),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(interfaceAddress, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccInterfacesSettled,
					resource.TestCheckResourceAttr(interfaceAddress, "description", ""),
					resource.TestCheckResourceAttr(interfaceAddress, "aliases.#", "0"),
				),
			},
		},
	})
}

// Two VLANs on one parent. Terraform creates, changes and deletes them at the
// same time, and TrueNAS has one set of staged changes for both.
func TestAccNetworkInterfaceResource_vlan(t *testing.T) {
	_, spare := testAccInterfaces(t)
	config := func(tag int, arguments string) string {
		vlan := func(name string, number, tag int) string {
			return fmt.Sprintf(`
resource "truenas_network_interface" %q {
  type                  = "VLAN"
  name                  = "vlan%d"
  vlan_parent_interface = %q
  vlan_tag              = %d
  aliases               = [{ address = "192.0.2.%d", netmask = 28 }]
%s
}
`, name, number, spare, tag, 16*number+1, arguments)
		}
		return vlan("test", 5, tag) + vlan("other", 6, tag+1)
	}
	const other = "truenas_network_interface.other"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccInterfaceDestroyed,
		Steps: []resource.TestStep{
			{
				Config: config(105, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccInterfacesSettled,
					resource.TestCheckResourceAttr(interfaceAddress, "id", "vlan5"),
					resource.TestCheckResourceAttr(interfaceAddress, "vlan_tag", "105"),
					resource.TestCheckNoResourceAttr(interfaceAddress, "vlan_pcp"),
					resource.TestCheckResourceAttr(other, "vlan_tag", "106"),
				),
			},
			{
				ResourceName:      interfaceAddress,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: config(205, `
  vlan_pcp    = 3
  description = "acctest"
  mtu         = 1400`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(interfaceAddress, plancheck.ResourceActionUpdate),
						plancheck.ExpectResourceAction(other, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccInterfacesSettled,
					resource.TestCheckResourceAttr(interfaceAddress, "vlan_tag", "205"),
					resource.TestCheckResourceAttr(interfaceAddress, "vlan_pcp", "3"),
					resource.TestCheckResourceAttr(interfaceAddress, "mtu", "1400"),
					resource.TestCheckResourceAttr(other, "vlan_tag", "206"),
				),
			},
		},
	})
}

// A bridge that TrueNAS names, whose member is taken away and given back.
func TestAccNetworkInterfaceResource_bridge(t *testing.T) {
	_, spare := testAccInterfaces(t)
	member := fmt.Sprintf(`  bridge_members = [%q]`, spare)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccInterfaceDestroyed,
		Steps: []resource.TestStep{
			{
				Config: testAccInterface("BRIDGE", member),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccInterfacesSettled,
					resource.TestMatchResourceAttr(interfaceAddress, "name", regexp.MustCompile(`^br\d+$`)),
					resource.TestCheckResourceAttr(interfaceAddress, "bridge_members.0", spare),
				),
			},
			{
				ResourceName:      interfaceAddress,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: testAccInterface("BRIDGE", `  bridge_members = []`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(interfaceAddress, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckResourceAttr(interfaceAddress, "bridge_members.#", "0"),
			},
			{
				Config: testAccInterface("BRIDGE", member+`
  description = "acctest"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(interfaceAddress, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccInterfacesSettled,
					resource.TestCheckResourceAttr(interfaceAddress, "bridge_members.#", "1"),
					resource.TestCheckResourceAttr(interfaceAddress, "description", "acctest"),
				),
			},
		},
	})
}

// A link aggregation, with its protocol changed in place.
func TestAccNetworkInterfaceResource_lag(t *testing.T) {
	_, spare := testAccInterfaces(t)
	config := func(protocol string) string {
		return testAccInterface("LINK_AGGREGATION", fmt.Sprintf(`
  name         = "bond0"
  lag_protocol = %q
  lag_ports    = [%q]
  aliases      = [{ address = "192.0.2.10", netmask = 24 }]`, protocol, spare))
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccInterfaceDestroyed,
		Steps: []resource.TestStep{
			{
				Config: config("FAILOVER"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccInterfacesSettled,
					resource.TestCheckResourceAttr(interfaceAddress, "lag_protocol", "FAILOVER"),
					resource.TestCheckResourceAttr(interfaceAddress, "lag_ports.0", spare),
				),
			},
			{
				ResourceName:      interfaceAddress,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: config("LOADBALANCE"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(interfaceAddress, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					testAccInterfacesSettled,
					resource.TestCheckResourceAttr(interfaceAddress, "lag_protocol", "LOADBALANCE"),
				),
			},
		},
	})
}

// TrueNAS 27.0 refuses to commit a system without any address. The refused
// change must not stay staged: the next commit would be refused for the same
// reason, or would cut the system off. 25.10 has the check too, but it never
// fails there. The system goes off the network, the commit gets no answer, and
// TrueNAS undoes the change after a minute because nobody confirmed it.
func TestAccNetworkInterfaceResource_refusedCommit(t *testing.T) {
	api, spare := testAccInterfaces(t)
	c, err := testAccClient()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := testAccCtx()
	defer cancel()
	version, err := c.ServerVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	refusal := `At\s+least\s+one\s+interface\s+must\s+be\s+configured`
	if !version.AtLeast(27, 0) {
		refusal = `interface\.commit\s+timed\s+out`
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccInterfaceDestroyed,
		Steps: []resource.TestStep{
			{
				Config: testAccInterface("PHYSICAL", fmt.Sprintf(`
  name      = %q
  ipv4_dhcp = false
  ipv6_auto = false
  aliases   = []`, api)),
				ExpectError: regexp.MustCompile(refusal),
			},
			{
				PreConfig: func() {
					// On 25.10 the system may still be off the network.
					for end := time.Now().Add(2 * time.Minute); ; time.Sleep(5 * time.Second) {
						err := testAccInterfacesSettled(nil)
						if err == nil {
							return
						}
						if time.Now().After(end) {
							t.Fatal(err)
						}
					}
				},
				Config: testAccInterface("VLAN", fmt.Sprintf(`
  name                  = "vlan5"
  vlan_parent_interface = %q
  vlan_tag              = 5`, spare)),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: testAccInterfacesSettled,
			},
		},
	})
}

// An interface deleted outside Terraform is planned as a new one.
func TestAccNetworkInterfaceResource_disappears(t *testing.T) {
	_, spare := testAccInterfaces(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccInterfaceDestroyed,
		Steps: []resource.TestStep{
			{
				Config: testAccInterface("VLAN", fmt.Sprintf(`
  vlan_parent_interface = %q
  vlan_tag              = 5`, spare)),
				Check: func(s *terraform.State) error {
					c, err := testAccClient()
					if err != nil {
						return err
					}
					ctx, cancel := testAccCtx()
					defer cancel()
					return c.DeleteInterface(ctx, s.RootModule().Resources[interfaceAddress].Primary.ID, true)
				},
				ExpectNonEmptyPlan: true,
			},
		},
	})
}
