# RouterOS test container

Builds the RouterOS CHR image that the acceptance tests in `.github/workflows/module_testing.yml`
run against. It boots MikroTik's Cloud Hosted Router disk image under qemu inside an Alpine
container and exposes the API and REST ports.

## Why this lives here

The tests used to pull `vaerhme/routeros:v<version>` from Docker Hub. That image is published
only up to **v7.22**. This fork acceptance-tests **7.25.3**, plus the 7.26 release candidate for 7.26 evidence only.

Building here rather than publishing our own image avoids
redistributing MikroTik's disk image under this account, and — the part that actually matters —
means a pull request that bumps the version proves the image boots *in the same run that
consumes it*. A separately published image can drift from the code that depends on it with no
signal in this repository.

The cost is roughly a minute of build time per CI run, most of it downloading the CHR archive
from MikroTik.

## Upstream

Vendored from [vaerh/docker-routeros](https://github.com/vaerh/docker-routeros) at commit
`ba25a1910f00f865e5f71d089a3cff64973bd148`, which is MPL-2.0 licensed; `LICENSE` is that
project's, kept verbatim, and the maintainer attribution in the `Dockerfile` is untouched.
`scripts/` is an unmodified copy.

Four things differ from upstream:

1. `ROUTEROS_VERSION` is a build argument, defaulting to `7.25.3`, and `ROUTEROS_SHA256` pins the
   archive: the build verifies the digest before extracting.
2. The download is retried and written to disk before extraction instead of being piped into
   `bsdtar`. This image is built on every CI run rather than occasionally, so an intermittent
   transfer is intermittent CI — a truncated stream fails the extract and cannot be retried once
   started, and upstream's fallback to the bare `.vdi` cannot help because MikroTik publishes only
   the `.zip` and that URL answers 404.
3. `entrypoint_with_four_interfaces.sh` passes `-machine accel=kvm:tcg`. Its comment promised `-enable-kvm`
   while the command passed no acceleration flag at all, so every guest ran under software
   emulation — an order of magnitude slower, and slow enough that RouterOS sometimes had not
   finished booting before CI gave up waiting. The list has to go through `-machine`, since `-accel` takes a
   single accelerator and rejects `kvm:tcg`; both are preferred over `-enable-kvm`, which aborts on
   a host without `/dev/kvm` instead of degrading to emulation.
4. The same script takes `MAC_BASE` from the environment, so a restarted container keeps the interfaces of the router.

Everything else is byte-identical, so re-syncing stays a diff against upstream rather than a merge
of divergent trees. Items 2 and 3 are worth offering upstream.

## Changing the RouterOS version

The CI matrix runs the full suite on 7.25.3. On the 7.26 release candidate it runs the 7.26
tests, the upgrades and the tests that need an extra package. Each job passes the same version as the Docker build argument `ROUTEROS_VERSION`
and the test environment variable `ROS_VERSION`, together with that version's
`ROUTEROS_SHA256`, so the downloaded CHR image and the tests agree. The Dockerfile defaults
also select `7.25.3` for local builds. Change a version and its digest together. Earlier RouterOS versions are outside the support scope.

Check the target version exists first; not every RouterOS release ships a CHR `.vdi`:

```
curl -sI https://download.mikrotik.com/routeros/7.25.3/chr-7.25.3.vdi.zip | head -1
```

## Running it locally

```
docker build -t routeros-test .github/docker-routeros
docker run -d --name routeros \
  --cap-add=NET_ADMIN --device /dev/net/tun --device /dev/kvm \
  -p 127.0.0.1:443:443 -p 127.0.0.1:8728:8728 -p 127.0.0.1:8729:8729 \
  --entrypoint /routeros/entrypoint_with_four_interfaces.sh \
  routeros-test
docker logs -f routeros    # wait for the MikroTik banner before connecting
```

It boots to a blank-password `admin` account. `/dev/kvm` makes it much faster where it is
available; without it qemu falls back to software emulation and the boot takes appreciably
longer.

The CI setup script (`.github/scripts/setup_routeros.go`) prepares a disposable VM,
enables TLS API/REST, creates the shared test fixtures, and releases `serial0` from
the console for port acceptance tests. Run it before the suite; no manual serial
console changes are needed. Do not run this fixture setup against a production router.

## Tests that need an extra package

CHR has no container, user-manager or wireless package, so the normal jobs skip the tests that need one. The job
`RouterOS <version> packages` installs them (`.github/scripts/install_packages.sh`) and runs only these tests
(`.github/scripts/packagetests`). It fails if one of them is skipped.

- **A new test** is found by its code: a skip message with the word "package" or "installed", or a switch with a name such
  as `ROS_CONTAINER_TESTS`. The unit job fails for a skip whose reason it does not know. A new switch also has to be set in
  the workflow, and a new image added to `install_packages.sh`. Without that this job fails.
- **A new RouterOS version** needs the checksums of its packages in `.github/scripts/packages.sha256`.
- **A known failure** is in `knownFailures` in `packagetests/main.go` with its issue. The job fails when the test passes, so
  the fix has to remove the entry.

To run it without the other parts of the suite (the unit and layer-2 jobs still run): `gh workflow run module_testing.yml --ref BRANCH -f packages=true`, with `-f run=REGEX` for some of
its tests.
