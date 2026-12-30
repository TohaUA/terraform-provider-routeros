resource "routeros_app" "worker" {
  disabled = true
  yaml = yamlencode({
    name = "example-worker"
    services = {
      worker = {
        image   = "docker.io/library/alpine:3.22"
        command = ["/bin/sh", "-c", "while true; do sleep 60; done"]
      }
    }
  })
}

# Cleanup permanently removes downloaded images and App data.
# Disable the App before requesting cleanup.
resource "routeros_app_cleanup" "worker" {
  numbers = routeros_app.worker.id
  triggers = {
    request = "cleanup-1" # Change only when another cleanup is intended.
  }
}
