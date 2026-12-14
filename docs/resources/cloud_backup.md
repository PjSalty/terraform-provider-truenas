---
page_title: "truenas_cloud_backup Resource - terraform-provider-truenas"
subcategory: "Auth & Integration"
description: |-
  Manages a cloud backup (restic) task on TrueNAS SCALE.
---

# truenas_cloud_backup (Resource)

Manages a cloud backup (restic) task on TrueNAS SCALE.

Creating or changing a task opens the restic repository, so the credential and
the password have to work at that moment. TrueNAS creates the repository if it
does not exist, and the bucket too where it can, as with S3. Destroying the
resource keeps both.

Managed attributes map directly to the TrueNAS SCALE API. Changes are applied
via the JSON-RPC endpoint on the target system; mutations that cannot be
represented in-place force a resource replacement as noted below.

## Example Usage

### Basic

```terraform
resource "truenas_cloudsync_credential" "offsite" {
  name          = "offsite"
  provider_type = "S3"
  provider_attributes_json = jsonencode({
    access_key_id     = var.s3_access_key_id
    secret_access_key = var.s3_secret_access_key
    region            = "us-east-1"
  })
}

resource "truenas_cloud_backup" "example" {
  path        = "/mnt/tank/backup"
  credentials = tonumber(truenas_cloudsync_credential.offsite.id)
  password    = "restic-repo-password"
  keep_last   = 30
  enabled     = true
  attributes_json = jsonencode({
    bucket = "example-restic"
    folder = "truenas"
  })
  schedule_minute = "0"
  schedule_hour   = "5"
}
```

## Argument Reference

The following arguments are supported:

* `path` - (Required) Local path to back up (must begin with /mnt or /dev/zvol).
* `credentials` - (Required) ID of the cloud credential to use for this task.
* `attributes_json` - (Required) Provider-specific attributes as a JSON object (e.g. jsonencode({bucket="b", folder="a"})). All providers need `folder`, and those with buckets need `bucket`.
* `password` - (Required) Password for the remote restic repository. TrueNAS refuses one that does not open an existing repository, so it cannot be changed here. Marked sensitive.
* `keep_last` - (Required) How many of the most recent backup snapshots to keep after each backup.
* `description` - (Optional) Human-readable name for the backup task. Default: ``.
* `pre_script` - (Optional) Bash script to run immediately before each backup. Default: ``.
* `post_script` - (Optional) Bash script to run immediately after each successful backup. Default: ``.
* `snapshot` - (Optional) Create a temporary snapshot of the dataset before each backup. Default: `false`.
* `include` - (Optional) Paths to pass to restic backup --include.
* `exclude` - (Optional) Paths to pass to restic backup --exclude.
* `args` - (Optional) Additional args (slated for removal upstream). Default: ``.
* `enabled` - (Optional) Whether this task is enabled. Default: `true`.
* `transfer_setting` - (Optional) One of DEFAULT, PERFORMANCE, FAST_STORAGE. Valid values: `DEFAULT`, `PERFORMANCE`, `FAST_STORAGE`. Default: `DEFAULT`.
* `schedule_minute` - (Optional) Default: `00`.
* `schedule_hour` - (Optional) Default: `*`.
* `schedule_dom` - (Optional) Default: `*`.
* `schedule_month` - (Optional) Default: `*`.
* `schedule_dow` - (Optional) Default: `*`.
* `timeouts` - (Optional) Configuration block for operation timeouts. See [below](#timeouts).

### Timeouts

The `timeouts` block supports:

* `create` - (Default `20m`) Timeout for creating the resource.
* `read` - (Default `5m`) Timeout for reading the resource.
* `update` - (Default `20m`) Timeout for updating the resource.
* `delete` - (Default `20m`) Timeout for deleting the resource.

## Attribute Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The unique identifier of the `truenas_cloud_backup` resource.

## Import

The `truenas_cloud_backup` resource can be imported using its identifier:

```shell
#!/usr/bin/env bash
terraform import truenas_cloud_backup.example 1
```
