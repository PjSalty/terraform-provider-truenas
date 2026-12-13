---
page_title: "Provider: TrueNAS"
description: |-
  The TrueNAS provider is used to manage storage, network, and virtualization
  resources on a TrueNAS SCALE system through its JSON-RPC 2.0 API over WebSocket.
---

# TrueNAS Provider

The TrueNAS provider is used to interact with the resources supported by
TrueNAS SCALE over its JSON-RPC 2.0 WebSocket API. Fully supported on
SCALE 25.10 and later. SCALE 25.04 works for the common resource surface
but lacks the APIs behind `nvmet_*`, `truenas_directory_services`, the
25.10 SMB `purpose` vocabulary, and some alert service types, use the
v1.10.x provider line there if you need those. The provider needs to be
configured with a base URL and an API key before it can be used.

Some resources need **TrueNAS 27.0 or newer**, because the API namespaces
behind them do not exist before it. Against an older server they fail with
a diagnostic naming the required version rather than an opaque
method-not-found:

| Requires 27.0 | What it manages |
|---|---|
| `truenas_container` | LXC containers |
| `truenas_container_device` | devices attached to a container |
| `truenas_lxc_config` (resource and data source) | system-wide container configuration |
| `truenas_container_images` (data source) | images a container can be built from |
| `truenas_share_webshare` | WebShare shares |
| `truenas_s3_config` | configuration of the S3 service |
| `truenas_s3_bucket` | S3 buckets |
| `truenas_s3_access_key` | access keys for S3 clients |

Individual 27.0 arguments on otherwise-supported resources are called out
in that resource's own documentation, and are only sent to a server that
has them: `truenas_smb_config.search_protocols`, `truenas_user.webshare`,
`truenas_pool.force_topology`, `truenas_mail_config.validate_certificate`,
`truenas_ntp_server.nts`, `truenas_nvmet_host.description`,
`truenas_system_advanced.nvidia`, `truenas_system_security.require_nts`,
`truenas_vm.video_model`, and the `ISCSI_DISK` device type on
`truenas_vm_device`.

Use the navigation to the left to read about the available resources and
data sources.

## Example Usage

```terraform
terraform {
  required_providers {
    truenas = {
      source  = "PjSalty/truenas"
      version = "~> 2.0"
    }
  }
}

provider "truenas" {
  url     = "https://truenas.example.com"
  api_key = var.truenas_api_key
}

resource "truenas_dataset" "example" {
  pool = "tank"
  name = "example"
}
```

## Authentication

The provider authenticates with a TrueNAS SCALE API key, generated
through the TrueNAS web UI under **Credentials → Local Users → root →
API Keys**. During the WebSocket handshake the key is passed to
`auth.login_ex` with the `API_KEY_PLAIN` mechanism when `username` is
set, or to the legacy `auth.login_with_api_key` when it is not. Once
the handshake succeeds the connection is authenticated for the
lifetime of the client.

~> **TrueNAS 27 removes the legacy call.** `auth.login_with_api_key`
is gone in TrueNAS 27, and its replacement
requires the account username alongside the key. Set `username` (or
`TRUENAS_USERNAME`) to the account the API key belongs to before
upgrading to TrueNAS 27; on 25.04 and later both paths work. On
default installs the admin account is `truenas_admin` (older systems
may use `root`); `auth.me` over the API confirms which account a key
belongs to.

Credentials can be provided in three ways, listed in order of precedence:

1. Static `api_key` argument on the `provider` block (discouraged, the
   value ends up in plan output and may be captured in state backends).
2. `TRUENAS_API_KEY` environment variable.
3. `TF_VAR_truenas_api_key` with a `variable "truenas_api_key" { sensitive = true }`
   block, populated from a secret store such as SOPS at shell invocation time.

## Safety rails

For the first `terraform plan` against a production system, set
`read_only = true`. Every mutating JSON-RPC call (every `*.create`, `*.update`,
`*.delete`, plus the named mutators like `pool.export`) is refused
at the client layer before any wire call is made:

```terraform
provider "truenas" {
  url       = "https://truenas.example.com"
  api_key   = var.truenas_api_key
  read_only = true
}
```

For the first `terraform apply` that performs real writes, leave
`read_only = false` but set `destroy_protection = true`. Creates and
updates flow through normally; deletes (`*.delete`, `pool.export`,
etc.) are still refused at the client layer:

```terraform
provider "truenas" {
  url                = "https://truenas.example.com"
  api_key            = var.truenas_api_key
  destroy_protection = true
}
```

Both flags can also be set through environment variables:
`TRUENAS_READ_ONLY=1` and `TRUENAS_DESTROY_PROTECTION=1`. The environment
variables take precedence over the values set in HCL, so they can be
used as an operational emergency brake without editing the provider
block.

A fully worked smoke-test workspace exercising both flags is available
at `examples/prod-smoke/` in the provider repository.

<!-- schema generated by tfplugindocs -->
## Schema

### Optional

- `api_key` (String, Sensitive) API key for authenticating with TrueNAS
  SCALE. Can also be set via the `TRUENAS_API_KEY` environment variable.
- `destroy_protection` (Boolean) When true, the provider refuses every
  destructive JSON-RPC call (every `*.delete`, plus named mutators
  like `pool.export`) at the client layer before the wire call.
  Can also be set via the `TRUENAS_DESTROY_PROTECTION` environment
  variable.
- `insecure_skip_verify` (Boolean) Skip TLS certificate verification.
  Only use this for self-signed test environments. Can also be set via
  the `TRUENAS_INSECURE_SKIP_VERIFY` environment variable.
- `read_only` (Boolean) When true, the provider refuses every mutating
  JSON-RPC call at the client layer before the wire call. Can also
  be set via the `TRUENAS_READ_ONLY` environment variable.
- `request_timeout` (String) Per-JSON-RPC-call timeout as a Go
  `time.Duration` string (for example `"60s"`, `"2m"`). Defaults to
  `60s` if unset.
- `url` (String) Base URL of the TrueNAS SCALE instance (for example
  `https://truenas.example.com`). HTTPS is required. Can also be set
  via the `TRUENAS_URL` environment variable.
