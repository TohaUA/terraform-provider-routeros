resource "routeros_app" "worker" {
  disabled = false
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

resource "routeros_app_restart" "worker" {
  numbers = routeros_app.worker.id
  triggers = {
    request = "restart-1" # Change explicitly to restart again.
  }
}
