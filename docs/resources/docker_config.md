---
page_title: "truenas_docker_config Resource - terraform-provider-truenas"
subcategory: "Virtualization"
description: |-
  Manages the apps service on TrueNAS SCALE: the pool apps run on, their networks, and the registries their images come from. Singleton resource.
---

# truenas_docker_config (Resource)

Manages the apps service on TrueNAS SCALE: the pool apps run on, their networks,
and the registries their images come from. TrueNAS runs apps with docker.

This resource is a **singleton**, TrueNAS has exactly one.

A setting that is not configured keeps the value it has. Adding this resource
for one setting does not change the others.

## Example Usage

### A pool for apps

```hcl
resource "truenas_docker_config" "this" {
  pool = "tank"
}

resource "truenas_app" "syncthing" {
  app_name    = "syncthing"
  catalog_app = "syncthing"
  train       = "stable"
  values      = "{}"

  # An app needs the pool first.
  depends_on = [truenas_docker_config.this]
}
```

### Registry mirrors and address ranges

```hcl
resource "truenas_docker_config" "this" {
  pool = "tank"

  registry_mirrors = [
    { url = "https://mirror.example.com" },
    { url = "http://registry.lan.example.com:5000", insecure = true },
  ]

  address_pools = [
    { base = "172.20.0.0/16", size = 24 },
    { base = "fdd0::/48", size = 64 },
  ]
}
```

### Move the apps to another pool

```hcl
resource "truenas_docker_config" "this" {
  pool                 = "ssd"
  migrate_applications = true

  timeouts {
    update = "3h"
  }
}
```

## Argument Reference

* `pool` - (Optional) The pool that apps and their data are on. An empty string
  turns the apps service off. Changing it stops every app, see
  [below](#changing-the-pool).
* `migrate_applications` - (Optional) Move the apps along when `pool` changes to
  another pool. Without it they stay on the old pool, and the new one starts
  without apps. Defaults to `false`. It has no effect while `pool` stays the
  same.
* `enable_image_updates` - (Optional) Check for newer images of the apps.
* `address_pools` - (Optional) The address ranges that the networks of apps are
  taken from, at least one. They must not overlap with a network TrueNAS is in.
  Each entry has:
  * `base` - (Required) The range in CIDR notation, such as `172.17.0.0/12`.
  * `size` - (Required) The prefix length of each network taken from the range,
    such as `24`.
* `cidr_v6` - (Optional) The IPv6 network of docker's default bridge, such as
  `fdd0::/64`.
* `registry_mirrors` - (Optional) Mirrors that docker pulls images through, in
  the order it tries them. An empty list removes them all. Each entry has:
  * `url` - (Required) The URL of the mirror.
  * `insecure` - (Optional) Accept plain HTTP, and a certificate that cannot be
    verified. It must be `true` for an `http://` URL. Defaults to `false`.
* `nvidia` - (Optional) Let apps use an NVIDIA GPU. For TrueNAS 25.10 only: 27.0
  moved the setting to the `nvidia` argument of
  [`truenas_system_advanced`](system_advanced.md). This one is null there, and
  setting it is an error.
* `timeouts` - (Optional) Configuration block for operation timeouts. See [below](#timeouts).

### Timeouts

The `timeouts` block supports:

* `create` - (Default `20m`) Timeout for creating the resource.
* `read` - (Default `5m`) Timeout for reading the resource.
* `update` - (Default `20m`) Timeout for updating the resource. Moving many apps
  to another pool can take longer.
* `delete` - (Default `20m`) Timeout for deleting the resource.

## Attribute Reference

In addition to the arguments above:

* `id` - Always `docker_config`.

## Import

```shell
terraform import truenas_docker_config.this docker_config
```

## Behavior notes

### Changing the pool

No app runs while TrueNAS changes the pool. What happens next depends on the
configuration:

| Change | The apps |
| ------ | -------- |
| to another pool, `migrate_applications = true` | are copied to the new pool, and the ones that were running start there |
| to another pool | stay on the old pool, the new one starts without apps |
| to `""` | stay on the old pool, and no app runs |

Apps that stay behind are there again when `pool` names their pool again, but
TrueNAS does not start them. The plan warns whenever a change leaves them
behind.

A migration leaves the old copy on the old pool. TrueNAS refuses to move apps to
a pool that already has an `ix-apps` dataset, so delete the old one before moving
back.

### What interrupts apps

* Changing `address_pools` or `cidr_v6` restarts docker and redeploys every
  running app.
* Changing `registry_mirrors` restarts docker, and so does `nvidia` on TrueNAS
  25.10.
* `enable_image_updates` changes nothing about running apps.

The provider sends only the settings that differ from what TrueNAS has, so an
apply that changes one of them does not trigger the others.

On TrueNAS 25.10, do not turn `nvidia` on in the apply that migrates the apps.
TrueNAS stores the setting then, but does not load the driver.

### Mirrors on TrueNAS 25.10

TrueNAS 25.10 keeps secure and insecure mirrors in two lists. The order within
each kind is kept, the order between the two kinds is not.

### Destroy

Destroying the resource only removes it from the Terraform state. The apps
service keeps its pool and settings, and the apps keep running.
