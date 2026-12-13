resource "truenas_docker_config" "this" {
  pool                 = "tank"
  enable_image_updates = true

  registry_mirrors = [
    { url = "https://mirror.example.com" },
    { url = "http://registry.lan.example.com:5000", insecure = true },
  ]
}

resource "truenas_app" "syncthing" {
  app_name    = "syncthing"
  catalog_app = "syncthing"
  train       = "stable"
  values      = "{}"

  # An app needs the pool first.
  depends_on = [truenas_docker_config.this]
}
