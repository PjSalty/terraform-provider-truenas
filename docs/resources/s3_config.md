---
page_title: "truenas_s3_config Resource - terraform-provider-truenas"
subcategory: "Sharing"
description: |-
  Manages the configuration of the S3 service on TrueNAS SCALE. Singleton resource. Requires TrueNAS 27.0 or newer.
---

# truenas_s3_config (Resource)

Manages the configuration of the S3 service: the addresses it listens on, its
certificate, and the access that applies to every bucket.

This resource is a **singleton**, TrueNAS has exactly one.

~> **Requires TrueNAS 27.0 or newer.** The S3 service is new in 27.0. On an
older server every operation fails with a message that names the required
version.

This resource does not start the service. Use
[`truenas_service`](service.md) with `service = "s3"` for that.

## Example Usage

```hcl
resource "truenas_dataset" "s3" {
  pool = "tank"
  name = "s3"
}

resource "truenas_s3_config" "this" {
  # With an empty list, the service listens on every IPv4 address, port 9000.
  listeners = [
    { address = "0.0.0.0", port = 9000, tls = true },
  ]

  # 0 uses the certificate of the web interface.
  certificate = 0
  region      = "home"

  # Buckets that name no dataset get theirs here.
  managed_root_dataset = truenas_dataset.s3.id
}

# Start the service now and at boot.
resource "truenas_service" "s3" {
  service = "s3"
  enable  = true
}
```

## Argument Reference

Every argument is optional. Anything the configuration leaves out keeps its
value on the server and is read back into state.

* `listeners` - (Optional) The addresses the service listens on, at most 8. An
  empty list listens on every IPv4 address, port 9000, without TLS. A change
  restarts the service. See [listeners](#listeners).
* `certificate` - (Optional) ID of the certificate for the TLS listeners. `0`
  means the certificate of the web interface.
* `global_grants` - (Optional) Access that applies to every bucket, at most one
  grant for each user, group or everyone. A `DENY` here outranks every grant of
  a bucket. An empty list removes all of them. See [global_grants](#global_grants).
* `managed_root_dataset` - (Optional) An existing dataset under which TrueNAS
  creates the datasets of buckets that name none, including buckets an S3
  client creates. Empty refuses bucket creation by S3 clients.
  See [Deleting the managed root dataset](#deleting-the-managed-root-dataset).
* `region` - (Optional) The region name the service reports, up to 63 lowercase
  letters, digits and hyphens. May be empty.
* `servers` - (Optional) Number of server threads, 1 to 12 and not more than
  the system has CPUs. TrueNAS defaults to `1`.
* `log_level` - (Optional) `ERROR`, `WARNING`, `NOTICE`, `INFO` or `DEBUG`.
  TrueNAS defaults to `NOTICE`.
* `default_audit` - (Optional) The S3 actions to audit on every bucket that has
  no `audit` of its own, such as `PutObject`, or `["ALL"]` for every action.
  Needs a TrueNAS license that includes S3 auditing.
* `default_audit_overflow` - (Optional) What happens when audit records come in
  faster than they can be written. `DROP` loses the record, `BACKPRESSURE` tells
  the client to try again. TrueNAS defaults to `DROP`; `BACKPRESSURE` needs a
  license that includes S3 auditing.
* `timeouts` - (Optional) Configuration block for operation timeouts. See [below](#timeouts).

### listeners

* `address` - (Required) An address of this system, or `0.0.0.0` or `::` for
  all of them. It has to be a static address: TrueNAS refuses one that comes
  from DHCP.
* `port` - (Optional) The TCP port. Defaults to `9000`.
* `tls` - (Optional) Whether to serve this address over TLS, with
  `certificate`. Defaults to `false`.

### global_grants

* `principal_type` - (Required) `USER`, `GROUP`, or `EVERYONE` for everyone with
  a valid access key.
* `xid` - (Optional) The uid of the user or the gid of the group. Required for
  `USER` and `GROUP`, and not allowed for `EVERYONE`.
* `access` - (Required) `READONLY`, `WRITEONLY` or `READWRITE`. `DENY` refuses
  everything, also to the owner of the bucket.

### Timeouts

The `timeouts` block supports:

* `create` - (Default `20m`) Timeout for creating the resource.
* `read` - (Default `5m`) Timeout for reading the resource.
* `update` - (Default `20m`) Timeout for updating the resource.
* `delete` - (Default `20m`) Timeout for deleting the resource.

## Attribute Reference

* `id` - Fixed singleton identifier. Always `"s3_config"`.

## Import

```shell
terraform import truenas_s3_config.this s3_config
```

The ID is the literal string `s3_config`; any other value is rejected.

## Behavior notes

### Delete is a no-op

Removing this resource changes nothing on TrueNAS. The configuration always
exists, so Terraform only stops managing it. `global_grants` stay in force too:
to take that access away, apply `global_grants = []` first.

### Deleting the managed root dataset

TrueNAS refuses every change to this configuration while
`managed_root_dataset` names a dataset that does not exist. Set it to another
dataset or to `""` before you delete the dataset.
