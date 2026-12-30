resource "routeros_app" "worker" {
  # Set false to download the image and start the App.
  disabled  = true
  network   = "internal"
  use_https = false
  yaml = yamlencode({
    name = "example-worker"
    services = {
      worker = {
        image   = "docker.io/library/alpine:3.22"
        command = ["/bin/sh", "-c", "while true; do sleep 60; done"]
        environment = {
          ROUTER = "[networkRouterIP]"
        }
      }
    }
  })

  # With disabled = false, Terraform waits until the App runs. Set false for an
  # App that does not keep running, such as a one-shot container.
  wait_for_running = true
}

# Adopt an App from the catalog. Terraform never creates or removes its entry.
resource "routeros_app" "pihole" {
  name     = "pihole"
  disabled = false # Terraform waits until the App runs.

  # Destroy leaves the App and its data on the router. Set true to delete the data.
  cleanup_on_destroy = false

  timeouts {
    create = "30m"
  }
}
