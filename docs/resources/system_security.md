---
page_title: "truenas_system_security Resource - terraform-provider-truenas"
subcategory: "System"
description: |-
  Manages the system-wide security settings on TrueNAS SCALE. Singleton resource.
---

# truenas_system_security (Resource)

Manages the system-wide security settings on TrueNAS SCALE: authenticated time,
FIPS mode, STIG mode, and the rules for the passwords of local users.

This resource is a **singleton**, TrueNAS has exactly one.

A setting that is not configured keeps the value it has. Adding this resource
for one setting does not change the others.

~> **License.** TrueNAS turns `enable_fips`, `enable_gpos_stig` and the password
rules on only with an Enterprise license. `require_nts` works without one.

## Example Usage

### Authenticated time only

```hcl
resource "truenas_ntp_server" "nts" {
  address = "time.cloudflare.com"
  nts     = true
}

resource "truenas_system_security" "this" {
  require_nts = true

  # TrueNAS refuses require_nts until a server with nts exists.
  depends_on = [truenas_ntp_server.nts]
}
```

### Password rules

```hcl
resource "truenas_system_security" "this" {
  min_password_length         = 14
  password_complexity_ruleset = ["UPPER", "LOWER", "NUMBER"]
  password_history_length     = 5
  max_password_age            = 180
}
```

## Argument Reference

* `enable_fips` - (Optional) Turn FIPS mode on. Needs an Enterprise license.
* `enable_gpos_stig` - (Optional) Turn the General Purpose Operating System STIG
  mode on. Needs `enable_fips` and an Enterprise license. TrueNAS checks several
  more conditions, two-factor authentication among them, and names the one that
  is missing.
* `require_nts` - (Optional) Set the clock only from time servers with Network
  Time Security. Servers without it are ignored, the ones from DHCP included. At
  least one [`truenas_ntp_server`](ntp_server.md) with `nts` has to exist first.
  Requires TrueNAS 27.0 or newer; null on an older server, where setting it is an
  error.
* `min_password_age` - (Optional) The number of days before a user can change a
  new password. It must be lower than `max_password_age`. `0` means there is no
  such rule.
* `max_password_age` - (Optional) The number of days until a password expires, 7
  to 365. The user cannot log in after that. `0` means passwords do not expire.
* `password_complexity_ruleset` - (Optional) The kinds of characters a password
  needs: `UPPER`, `LOWER`, `NUMBER`, `SPECIAL`. An empty set means there is no
  such rule.
* `min_password_length` - (Optional) The shortest password allowed, at least 8.
  `0` means there is no such rule.
* `password_history_length` - (Optional) How many earlier passwords cannot be
  used again, at most 10. `0` means there is no such rule.
* `timeouts` - (Optional) Configuration block for operation timeouts. See [below](#timeouts).

### Timeouts

The `timeouts` block supports:

* `create` - (Default `20m`) Timeout for creating the resource.
* `read` - (Default `5m`) Timeout for reading the resource.
* `update` - (Default `20m`) Timeout for updating the resource.
* `delete` - (Default `20m`) Timeout for deleting the resource.

## Attribute Reference

In addition to the arguments above:

* `id` - Always `system_security`.

## Import

```shell
terraform import truenas_system_security.this system_security
```

## Behavior notes

* **Restart.** TrueNAS asks for a restart after `enable_fips` or
  `enable_gpos_stig` changes. With high availability it restarts the other
  controller by itself, right away.
* **STIG mode fills in password rules.** Turning `enable_gpos_stig` on sets every
  password rule that has no value. The plan shows them as `(known after apply)`.
  Leave such a rule out or give it a value: `0`, or an empty ruleset, is an
  error together with STIG mode. The values have to meet the STIG as well:
  `max_password_age` at most 60, `password_history_length` at least 5,
  `min_password_length` at least 15, and all four kinds of characters in
  `password_complexity_ruleset`.
* **Destroy turns `require_nts` off and leaves everything else as it is.** While
  it is on, TrueNAS does not delete the last time server with `nts`, so
  destroying both would fail. The plan warns about it. Taking this resource away
  never turns FIPS mode, STIG mode or a password rule off.
