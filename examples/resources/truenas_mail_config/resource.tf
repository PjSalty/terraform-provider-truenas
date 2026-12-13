resource "truenas_mail_config" "this" {
  fromemail      = "truenas@example.com"
  fromname       = "TrueNAS"
  outgoingserver = "smtp.example.com"
  port           = 587
  security       = "TLS"
  smtp           = true
  user           = "truenas"
  pass           = "smtp-password"

  # TrueNAS 27.0 or newer: accept a mail server with a self-signed certificate.
  # validate_certificate = false
}
