---
page_title: "truenas_pool Resource - terraform-provider-truenas"
subcategory: "Storage"
description: |-
  Manages a ZFS pool on TrueNAS SCALE. Creation is asynchronous and the topology is passed through to the API as a raw JSON object to avoid modeling the deeply-nested discriminated-union schema.
---

# truenas_pool (Resource)

Manages a ZFS pool on TrueNAS SCALE. Creation is asynchronous and the topology is passed through to the API as a raw JSON object to avoid modeling the deeply-nested discriminated-union schema.

TrueNAS uses all arguments except `name` only when it creates a pool, so a
change to one of them never changes an existing pool. Terraform either saves the
new value and warns that the pool stays as it is, or replaces the pool, as noted
below.

~> **Replacing a pool destroys all data in it.** That happens when `name`
changes, or a saved `topology_json` or `encryption_options_json`. The plan then
says "must be replaced" and warns that the pool is destroyed. Set
`destroy_protection = true` on the provider, or `prevent_destroy` on the
resource, to rule it out.

## Example Usage

### Basic

```terraform
# Creating a pool requires raw disk device names, which is only safe
# on fresh hardware. The topology is passed through as JSON to avoid
# modelling TrueNAS's deeply-nested vdev schema in HCL.
resource "truenas_pool" "example" {
  name = "tank"

  topology_json = jsonencode({
    data = [
      {
        type  = "MIRROR"
        disks = ["sda", "sdb"]
      }
    ]
  })

  encryption = false
}
```

## Argument Reference

The following arguments are supported:

* `name` - (Required) The name of the pool (1-50 characters). Changing this attribute forces a new resource to be created.
* `topology_json` - (Optional) The pool topology as a raw JSON object. Must contain at least a `data` key with a list of vdev definitions (e.g. {"data":[{"type":"MIRROR","disks":["sda","sdb"]}]}). May also contain cache, log, spares, special, and dedup keys. Required on create. TrueNAS does not report it, see [Import](#import). Changing a saved value forces a new pool.
* `encryption` - (Optional) Whether to create a ZFS-encrypted root dataset for this pool. Only used when the pool is created.
* `force_topology` - (Optional) Bypass topology policy validation, allowing
  data vdevs that differ in type or width from the rest of the pool.
  **Requires TrueNAS 27.0 or newer**; only sent when set, so leaving it unset
  is safe on any version. Only used when the pool is created.
* `encryption_options_json` - (Optional, Sensitive) Encryption options as a raw
  JSON object: `generate_key`, `passphrase`, `key`, `pbkdf2iters`. Changing a
  saved value forces a new pool. Terraform hides it in its output, and the state
  file still has it in plain text.

  Two of these changed in TrueNAS 27.0 and the provider validates them against
  the connected server before creating the pool, so a bad key is a plan-time
  diagnostic instead of a validation error partway through a create:

  | key | constraint |
  | --- | --- |
  | `algorithm` | accepted only on TrueNAS 25.10 and older; removed in 27.0 |
  | `pbkdf2iters` | minimum 1300000 on 27.0 and newer (was 100000) |
* `deduplication` - (Optional) Deduplication mode: ON, VERIFY, OFF, or unset. Valid values: `ON`, `VERIFY`, `OFF`. Only used when the pool is created.
* `checksum` - (Optional) Checksum algorithm: ON, OFF, FLETCHER2, FLETCHER4, SHA256, SHA512, SKEIN, EDONR, BLAKE3. Valid values: `ON`, `OFF`, `FLETCHER2`, `FLETCHER4`, `SHA256`, `SHA512`, `SKEIN`, `EDONR`, `BLAKE3`. Only used when the pool is created.
* `allow_duplicate_serials` - (Optional) Whether to allow disks with duplicate serial numbers in this pool. Only used when the pool is created.
* `timeouts` - (Optional) Configuration block for operation timeouts. See [below](#timeouts).

### Timeouts

The `timeouts` block supports:

* `create` - (Default `20m`) Timeout for creating the resource.
* `read` - (Default `5m`) Timeout for reading the resource.
* `update` - (Default `20m`) Timeout for updating the resource.
* `delete` - (Default `20m`) Timeout for deleting the resource.

## Attribute Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The unique identifier of the `truenas_pool` resource.
* `guid` - The ZFS GUID of the pool.
* `path` - The filesystem mount path of the pool.
* `status` - The current status of the pool (ONLINE, DEGRADED, FAULTED, ...).
* `healthy` - Whether the pool is in a healthy state.

## Import

The `truenas_pool` resource can be imported using its identifier:

```shell
#!/usr/bin/env bash
# Pools are imported by their numeric ID
terraform import truenas_pool.example 1
```

TrueNAS does not report how a pool was created. After an import, the first
apply saves the arguments in your configuration and changes nothing on TrueNAS.
The plan warns about it, because the provider cannot check them against the
pool. Leave `topology_json` out if you only want to manage what is on the pool.
