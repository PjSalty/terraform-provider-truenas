resource "truenas_ntp_server" "internal" {
  address = "ntp.example.com"
  prefer  = true
}

# Authenticated time. Requires TrueNAS 27.0 or newer.
resource "truenas_ntp_server" "nts" {
  address = "time.cloudflare.com"
  nts     = true
}
