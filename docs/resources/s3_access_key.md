---
page_title: "truenas_s3_access_key Resource - terraform-provider-truenas"
subcategory: "Sharing"
description: |-
  Manages an access key for the S3 service on TrueNAS SCALE. Requires TrueNAS 27.0 or newer.
---

# truenas_s3_access_key (Resource)

Manages an access key for the S3 service. S3 clients sign their requests with
the key, and act as the account it belongs to.

~> **Requires TrueNAS 27.0 or newer.** The S3 service is new in 27.0. On an
older server every operation fails with a message that names the required
version.

~> **The secret is in the Terraform state.** It is marked as sensitive, so
Terraform hides it in its output, and the state file still has it in plain
text. Protect the state accordingly.

## Example Usage

```hcl
resource "truenas_s3_access_key" "backup" {
  name     = "backup"
  username = "backup"

  # Optional. Left out, the key does not expire.
  expires_at = "2030-01-31T00:00:00Z"
}

output "s3_access_key" {
  value = truenas_s3_access_key.backup.access_key
}

output "s3_secret" {
  value     = truenas_s3_access_key.backup.secret
  sensitive = true
}
```

## Argument Reference

* `name` - (Required) A name for the key, unique among the S3 access keys.
* `username` - (Required) The local or directory account the key belongs to. It
  cannot be root. Changing it replaces the key.
* `access_key` - (Optional) The access key ID, 16 to 128 uppercase letters and
  digits. TrueNAS generates one when it is left out. Changing it replaces the
  key.
* `secret` - (Optional, Sensitive) The secret access key, 16 to 128 printable
  characters without spaces. TrueNAS generates one when it is left out.
  Changing it replaces the key.
* `enabled` - (Optional) Whether the key is accepted. Defaults to `true`.
* `expires_at` - (Optional) When the key stops working, as an RFC 3339 time
  such as `2030-01-31T00:00:00Z`. Left out, the key does not expire. TrueNAS
  refuses a time in the past.
* `manage_buckets` - (Optional) Whether an S3 client may create and delete
  buckets with this key. The account needs the role to manage S3 shares for it.
  Defaults to `false`.
* `timeouts` - (Optional) Configuration block for operation timeouts. See [below](#timeouts).

### Timeouts

The `timeouts` block supports:

* `create` - (Default `20m`) Timeout for creating the resource.
* `read` - (Default `5m`) Timeout for reading the resource.
* `update` - (Default `20m`) Timeout for updating the resource.
* `delete` - (Default `20m`) Timeout for deleting the resource.

## Attribute Reference

In addition to the arguments above:

* `id` - The numeric ID of the key.
* `status` - `ENABLED`, `DISABLED`, `EXPIRED`, `USER_MISSING` when the account
  is gone, or `SECRET_LOST` when TrueNAS cannot read the stored secret.

## Import

```shell
terraform import truenas_s3_access_key.backup 4
```

TrueNAS returns the secret only when a key is created, so `secret` is empty
after an import. Leave it out of the configuration of an imported key:
setting it replaces the key.

## Behavior notes

### A new secret

TrueNAS has no way to show a secret again, and the provider does not rotate one
in place. To get a new secret, replace the key:

```shell
terraform apply -replace=truenas_s3_access_key.backup
```

A key with the status `SECRET_LOST` is repaired the same way.

The old key stops working when it is deleted, before the new one is created. To
keep clients running, create a second key under another name and delete the old
one after the clients have moved.

### Deleting the account

TrueNAS deletes the keys of a local user together with the user. Terraform
then plans to create the key again.
