# Requires TrueNAS 27.0 or newer.

resource "truenas_group" "family" {
  name = "family"
}

# TrueNAS creates the dataset of this bucket, so it must not exist yet.
resource "truenas_s3_bucket" "photos" {
  name    = "photos"
  dataset = "tank/photos"
  owner   = "backup"

  grants = [
    {
      principal_type = "GROUP"
      xid            = truenas_group.family.gid
      access         = "READONLY"
    },
  ]
}

# An existing dataset, served read-only to everyone with an access key.
resource "truenas_s3_bucket" "media" {
  name    = "media"
  layout  = "DATASET"
  dataset = "tank/media"
  owner   = "backup"

  grants = [
    { principal_type = "EVERYONE", access = "READONLY" },
  ]
}
