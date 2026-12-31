#!/usr/bin/env bash
# Gives the disposable router of a CI job the extra packages in packages.sha256, the container device mode, and a
# formatted disk "tfacc". The job starts the router with an empty second disk and runs setup_routeros.go first.
#
# The router pulls the images of the container tests from a registry on the runner that answers for registry-1.docker.io.
# So only this script needs Docker Hub, and it can try again and use a mirror. A test with another image needs it in "images".
set -euo pipefail

: "${ROS_VERSION:?}"
registry_image=library/registry:3@sha256:b16f50434f3fc0f545c4b340b166b0d80f229c027859729bff1407396d006586
images=(
  library/alpine:3.21@sha256:bc21487101ae47172509130ee1092cc273a831968d64b617776d1f69c81e42ab
  library/alpine:3.22@sha256:49340b346798875b5592e5d420241f2f9cfba5f47e62ebb1446a1b34734e898f
)
pins=$(dirname "$(realpath "$0")")/packages.sha256
work=$(mktemp -d)

rest() { # path body [seconds]
  curl --silent --show-error --insecure --fail-with-body --write-out '\n' --max-time "${3:-30}" --user admin: \
    --header 'Content-Type: application/json' --data "$2" "https://127.0.0.1/rest$1"
}

upload() { # file
  curl --silent --show-error --max-time 60 --retry 3 --retry-all-errors --user admin: --upload-file "$1" "ftp://$address/"
}

# Runs the command with the address of an image at Docker Hub or its mirror, until it succeeds.
from_any_registry() { # image command...
  local image=$1 attempt host
  shift
  for attempt in 1 2 3; do
    for host in docker.io mirror.gcr.io; do
      "$@" "$host/$image" && return
    done
    sleep $((attempt * 15))
  done
  echo "::error::Cannot pull $image from Docker Hub or mirror.gcr.io. That is an outage or a rate limit, not a failed test."
  exit 1
}

wait_until() { # up|down
  for _ in $(seq 150); do
    if rest /system/resource/print '{}' 5 >/dev/null 2>&1; then state=up; else state=down; fi
    [ "$state" = "$1" ] && return
    sleep 2
  done
  echo "::error::The router is not $1 after five minutes."
  exit 1
}

echo "=== Download the packages and check them"
cd "$work"
grep -- "-$ROS_VERSION\.npk\$" "$pins" > wanted || { echo "::error::$pins has no package for RouterOS $ROS_VERSION."; exit 1; }
while read -r _ file; do
  curl --silent --show-error --fail --location --retry 5 --retry-all-errors --max-time 120 --output "$file" \
    "https://download.mikrotik.com/routeros/$ROS_VERSION/$file"
done < wanted
sha256sum --check wanted || { echo "::error::A package does not have the pinned SHA256."; exit 1; }

echo "=== Install them"
address=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' routeros)
while read -r _ file; do
  upload "$file"
done < wanted
rest /system/reboot '{}' || true # the router can close the connection before it answers
wait_until down
wait_until up

echo "=== Allow containers: the router applies it if the power goes off while the command waits"
rest /system/device-mode/update '{"container": "yes"}' 60 &
sleep 15
docker kill routeros
wait || true
docker start routeros
wait_until up

echo "=== Prepare the disk"
disk=$(rest /disk/print '{}' | jq -er '[.[] | select(.size == "4294967296")] | if length == 1 then .[0][".id"] else empty end')
rest /disk/set "{\".id\": \"$disk\", \"slot\": \"tfacc\"}"
rest /disk/format "{\".id\": \"$disk\", \"file-system\": \"ext4\"}" 120 > /dev/null
for attempt in $(seq 30); do
  rest /disk/print '{}' | jq -e 'any(.slot == "tfacc" and .fs == "ext4" and .mounted == "true")' >/dev/null && break
  [ "$attempt" -lt 30 ] || { echo "::error::The disk is not ready after a minute."; exit 1; }
  sleep 2
done
rest /app/settings/set '{"disk": "tfacc", "router-ip": "192.0.2.1", "lan-bridge": "bridge"}'

echo "=== Start the registry"
pull() { docker pull --quiet "$1" && pulled=$1; }
from_any_registry "$registry_image" pull
openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj /CN=registry-1.docker.io \
  -addext subjectAltName=DNS:registry-1.docker.io -keyout registry.key -out registry.crt 2>/dev/null
docker run --detach --name registry --volume "$work:/certs:ro" -e REGISTRY_LOG_LEVEL=warn -e REGISTRY_HTTP_ADDR=:443 \
  -e REGISTRY_HTTP_TLS_CERTIFICATE=/certs/registry.crt -e REGISTRY_HTTP_TLS_KEY=/certs/registry.key \
  "$pulled"
registry=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' registry)
push() { # source
  skopeo copy --quiet --retry-times 2 --dest-tls-verify=false "docker://$1" "docker://$registry/$name"
}
for image in "${images[@]}"; do
  name=${image%@*}
  from_any_registry "${name%:*}@${image#*@}" push
done
upload registry.crt
rest /certificate/import '{"file-name": "registry.crt", "passphrase": "", "trusted": "yes"}'
rest /ip/dns/static/add "{\"name\": \"registry-1.docker.io\", \"address\": \"$registry\"}"
# Docker Hub refuses this request without a login, so an answer shows that the router uses the registry on the runner.
rest /tool/fetch '{"url": "https://registry-1.docker.io/v2/", "check-certificate": "yes", "output": "none"}' >/dev/null ||
  { echo "::error::The router cannot use the registry on the runner."; docker logs registry 2>&1 | tail -20; exit 1; }

echo "=== Check the result"
rest /system/package/print '{}' | jq -r '.[] | select(.available != "true") | "\(.name) \(.version)"' | tee installed
while read -r _ file; do
  grep -qxF "${file%"-$ROS_VERSION.npk"} $ROS_VERSION" installed || { echo "::error::$file is not installed."; exit 1; }
done < wanted
rest /system/device-mode/print '{}' | jq -e '[.] | flatten[0].container | . == "true" or . == "yes"' >/dev/null ||
  { echo "::error::The device mode does not allow containers."; exit 1; }
