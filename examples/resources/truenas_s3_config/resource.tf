# The S3 service of TrueNAS 27.0 or newer. A singleton: TrueNAS has exactly
# one. A setting left out keeps its current value.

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
