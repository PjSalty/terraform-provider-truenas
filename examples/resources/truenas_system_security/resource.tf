resource "truenas_ntp_server" "nts" {
  address = "time.cloudflare.com"
  nts     = true
}

# Requires TrueNAS 27.0 or newer.
resource "truenas_system_security" "this" {
  require_nts = true

  # TrueNAS refuses require_nts until a server with nts exists.
  depends_on = [truenas_ntp_server.nts]
}
