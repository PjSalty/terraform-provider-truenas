resource "truenas_nvmet_host" "example" {
  hostnqn = "nqn.2014-08.org.nvmexpress:uuid:11111111-1111-1111-1111-111111111111"

  # TrueNAS 27.0 or newer.
  # description = "Backup host"
}
