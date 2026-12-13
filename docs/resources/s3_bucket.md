---
page_title: "truenas_s3_bucket Resource - terraform-provider-truenas"
subcategory: "Sharing"
description: |-
  Manages a bucket of the S3 service on TrueNAS SCALE. Requires TrueNAS 27.0 or newer.
---

# truenas_s3_bucket (Resource)

Manages a bucket of the S3 service. The TrueNAS API calls it an S3 share
(`sharing.s3`).

~> **Requires TrueNAS 27.0 or newer.** The S3 service is new in 27.0. On an
older server every operation fails with a message that names the required
version.

~> **Destroying a bucket keeps its data.** TrueNAS stops serving the bucket and
leaves its dataset, with every object in it, in place. See
[Destroy](#destroy).

## Example Usage

### A new bucket

TrueNAS creates the dataset, so it must not exist yet.

```hcl
resource "truenas_group" "family" {
  name = "family"
}

resource "truenas_s3_bucket" "photos" {
  name    = "photos"
  dataset = "tank/photos"
  owner   = "backup"

  grants = [
    {
      principal_type = "GROUP"
      xid            = truenas_group.family.gid
      access         = "READONLY"
    },
  ]
}
```

### The files of an existing dataset

The `DATASET` layout serves the files of a dataset read-only.

```hcl
resource "truenas_s3_bucket" "media" {
  name    = "media"
  layout  = "DATASET"
  dataset = "tank/media"
  owner   = "backup"

  grants = [
    { principal_type = "EVERYONE", access = "READONLY" },
  ]
}
```

### From the service to a key

```hcl
resource "truenas_user" "backup" {
  username     = "backup"
  full_name    = "Backup"
  group_create = true
  password     = var.backup_password
}

resource "truenas_dataset" "s3" {
  pool = "tank"
  name = "s3"
}

resource "truenas_s3_config" "this" {
  managed_root_dataset = truenas_dataset.s3.id
}

resource "truenas_service" "s3" {
  service = "s3"
  enable  = true
}

# No dataset here: TrueNAS creates tank/s3/backups.
resource "truenas_s3_bucket" "backups" {
  name  = "backups"
  owner = truenas_user.backup.username

  depends_on = [truenas_s3_config.this]
}

resource "truenas_s3_access_key" "backup" {
  name     = "backup"
  username = truenas_user.backup.username
}
```

## Argument Reference

* `name` - (Required) The bucket name, 3 to 63 lowercase letters, digits, dots
  and hyphens, starting and ending with a letter or digit.
* `owner` - (Required) The local or directory account that owns the bucket. The
  owner has full access without a grant. It cannot be root.
* `layout` - (Optional) `BUCKET` for a dataset that belongs to the S3 service,
  or `DATASET` to serve the files of an existing dataset read-only. Defaults to
  `BUCKET`. Changing it replaces the bucket.
* `dataset` - (Optional) The dataset that holds the bucket, such as
  `tank/photos`. With the `BUCKET` layout TrueNAS creates it, so it must not
  exist yet; left out, it is created under the `managed_root_dataset` of
  [`truenas_s3_config`](s3_config.md). With the `DATASET` layout it is required
  and must exist. Changing it replaces the bucket.
* `enabled` - (Optional) Whether the bucket is served. Defaults to `true`.
* `grants` - (Optional) Who may use the bucket besides its owner, at most one
  grant for each user, group or everyone. Left out, there are no grants, and
  one added elsewhere is removed by the next apply. See [grants](#grants).
* `permissions_model` - (Optional) What decides who may read and write: `S3` for
  the grants alone, or `MULTIPROTOCOL` for the grants and the file permissions
  together, for a bucket whose files are also shared over SMB or NFS. TrueNAS
  defaults to `S3`, and to `MULTIPROTOCOL` for the `DATASET` layout.
* `object_ownership` - (Optional) Who owns an uploaded object:
  `BUCKET_OWNER_ENFORCED`, `BUCKET_OWNER_PREFERRED` or `OBJECT_WRITER`. TrueNAS
  defaults to `BUCKET_OWNER_ENFORCED`. A `MULTIPROTOCOL` bucket always has
  `OBJECT_WRITER`, and moving one to `S3` requires this argument.
* `multipart_etag` - (Optional) The ETag of an object uploaded in parts:
  `MINTED` for an opaque value, or `COMPOSITE` for the standard S3 form, which
  some clients compute and compare. TrueNAS defaults to `MINTED`.
* `versioning` - (Optional) `OFF`, `ENABLED` or `SUSPENDED`. TrueNAS defaults to
  `OFF`. Once enabled it can be suspended and not turned off. Needs a TrueNAS
  license that includes S3 versioning, and the `BUCKET` layout.
* `snapshot_versions` - (Optional) Names of ZFS snapshots, with `*` and `?` as
  wildcards, whose files are offered as older object versions. Requires
  `versioning` to be `ENABLED` or `SUSPENDED`.
* `snapshot_versions_max` - (Optional) How many of the newest of those snapshots
  one listing of object versions covers. TrueNAS defaults to `64`.
* `object_lock` - (Optional) Whether objects can be locked against change and
  deletion. It cannot be turned off again. Requires `versioning` to be `ENABLED`
  and the `S3` permissions model.
* `object_lock_default_mode` - (Optional) The lock new objects get:
  `GOVERNANCE` or `COMPLIANCE`. Set together with `object_lock_default_days`,
  and only with `object_lock` on. Left out, new objects are not locked.
* `object_lock_default_days` - (Optional) How many days that lock lasts, 1 to
  36500.
* `audit` - (Optional) The S3 actions to audit on this bucket, or `["ALL"]` for
  every action. An empty list audits nothing. Left out, the bucket follows the
  `default_audit` of [`truenas_s3_config`](s3_config.md). Needs a TrueNAS
  license that includes S3 auditing.
* `audit_overflow` - (Optional) What happens when audit records come in faster
  than they can be written: `DROP` or `BACKPRESSURE`. Left out, the bucket
  follows [`truenas_s3_config`](s3_config.md). Needs the same license as `audit`.
* `timeouts` - (Optional) Configuration block for operation timeouts. See [below](#timeouts).

### grants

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

In addition to the arguments above:

* `id` - The numeric ID of the bucket.

## Import

```shell
terraform import truenas_s3_bucket.photos 7
```

## Behavior notes

### Destroy

Destroying the resource, or a change that replaces it, takes the bucket out of
service and leaves the dataset where it is. The same `dataset` cannot be used
for a new `BUCKET` bucket afterwards, because TrueNAS wants to create it
itself. To start empty, delete the dataset first. To serve the old objects
again, register the dataset with the TrueNAS API method `sharing.s3.recover`
and import the bucket. A `DATASET` bucket has nothing to recover: create it
again.

### What a configuration leaves out

`grants`, `audit`, `audit_overflow` and the two default lock arguments return
to "none" when you remove them. Every other optional argument keeps its current
value, or has the default named above.
