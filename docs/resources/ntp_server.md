---
page_title: "truenas_ntp_server Resource - terraform-provider-truenas"
subcategory: "System"
description: |-
  Manages a time server that TrueNAS SCALE sets its clock from.
---

# truenas_ntp_server (Resource)

Manages a time server that TrueNAS SCALE sets its clock from.

## Example Usage

### A server of your own

```hcl
resource "truenas_ntp_server" "internal" {
  address = "ntp.example.com"
  prefer  = true
}
```

### Authenticated time

With Network Time Security (NTS) the server proves who it is, so nobody between
the two can change the clock of your TrueNAS.

```hcl
resource "truenas_ntp_server" "nts" {
  address = "time.cloudflare.com"
  nts     = true
}
```

~> **One server with `nts` turns the others off.** As soon as TrueNAS has a
server with `nts`, it ignores every server without it, the ones from DHCP
included. If no server with `nts` can be reached, TrueNAS does not adjust the
clock. Configure more than one.

## Argument Reference

* `address` - (Required) The hostname or IP address of the server.
* `burst` - (Optional) Send a burst of packets when the server is reachable.
  Defaults to `false`.
* `iburst` - (Optional) Send a burst of packets when the server is unreachable.
  Defaults to `true`.
* `prefer` - (Optional) Prefer this server over the others. Defaults to `false`.
* `minpoll` - (Optional) The shortest time between two requests, as a power of
  two in seconds: `6` is 64 seconds. Defaults to `6`.
* `maxpoll` - (Optional) The longest time between two requests, as a power of
  two in seconds: `10` is 1024 seconds. It must be higher than `minpoll`, and at
  most `21` with `nts`. Defaults to `10`.
* `nts` - (Optional) Authenticate the server with Network Time Security.
  Requires TrueNAS 27.0 or newer; `true` on an older server is an error.
  Defaults to `false`. The server has to support NTS on TCP port 4460, and
  TrueNAS has to trust its certificate, which must match `address`.
* `force` - (Optional) Save the server without checking that it answers. Without
  it, TrueNAS refuses a server it cannot reach at that moment. Defaults to
  `false`.
* `timeouts` - (Optional) Configuration block for operation timeouts. See [below](#timeouts).

### Timeouts

The `timeouts` block supports:

* `create` - (Default `20m`) Timeout for creating the resource.
* `read` - (Default `5m`) Timeout for reading the resource.
* `update` - (Default `20m`) Timeout for updating the resource.
* `delete` - (Default `20m`) Timeout for deleting the resource.

## Attribute Reference

In addition to the arguments above:

* `id` - The numeric ID of the server.

## Import

```shell
terraform import truenas_ntp_server.internal 4
```

A TrueNAS usually has time servers configured already. To replace them, import
each one and then remove it from the configuration, or change its
`address`. `midclt call system.ntpserver.query` in a TrueNAS shell lists their
IDs.

## Behavior notes

When the system security settings require NTS, TrueNAS refuses a server without
`nts` and does not delete the last one that has it.
