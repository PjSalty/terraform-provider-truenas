resource "truenas_cloudsync_credential" "offsite" {
  name          = "offsite"
  provider_type = "S3"
  provider_attributes_json = jsonencode({
    access_key_id     = var.s3_access_key_id
    secret_access_key = var.s3_secret_access_key
    region            = "us-east-1"
  })
}

resource "truenas_cloud_sync" "example" {
  description   = "Offsite backup to S3"
  path          = "/mnt/tank/backup"
  credentials   = tonumber(truenas_cloudsync_credential.offsite.id)
  direction     = "PUSH"
  transfer_mode = "SYNC"
  enabled       = true
  attributes_json = jsonencode({
    bucket = "example-backup"
    folder = "truenas"
  })
  schedule_minute = "0"
  schedule_hour   = "4"
}
