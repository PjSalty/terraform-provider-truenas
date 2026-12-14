resource "truenas_dataset" "snap_source" {
  pool = "tank"
  name = "snap_source"
}

resource "truenas_snapshot_task" "example" {
  dataset         = truenas_dataset.snap_source.id
  recursive       = true
  lifetime_value  = 2
  lifetime_unit   = "WEEK"
  naming_schema   = "auto-%Y-%m-%d_%H-%M"
  schedule_minute = "0"
  schedule_hour   = "*/4"
  schedule_begin  = "08:00"
  schedule_end    = "20:00"
  enabled         = true
}
