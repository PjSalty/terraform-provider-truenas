# An access key for an account. TrueNAS generates the key ID and the secret.
# Requires TrueNAS 27.0 or newer.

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
