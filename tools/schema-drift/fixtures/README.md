# Hardware fixtures

One JSON file per board, written by `go run ./tools/schema-drift -capture`. CI compares each file with
the provider (`TestCommittedFixtures`), so the PoE, switch and Wi-Fi attributes stay checked without
the hardware. The format and the rules are described in [../README.md](../README.md#hardware-fixtures).

**There is no capture yet.** Boards that are wanted first:

| board | why | file |
|---|---|---|
| a hAP with Wi-Fi 6 or 7 | radios and the Wi-Fi driver package | `hap-<model>.json`, for example `hap-ax2.json` |
| RB5009, if possible a model with PoE-out | PoE menus, switch chip of a router | `rb5009-<model>.json` |
| CRS3xx or CRS5xx | switch menus, for example port isolation and QoS | `crs<model>.json`, for example `crs326.json` |
| CRS1xx or CRS2xx | the older switch menus (`routeros_interface_ethernet_switch_crs*`) | `crs<model>.json` |

Do not write or edit these files by hand, and do not copy data from CHR or from the manual into them.

## 1. Prepare the router

Use the RouterOS version the provider targets (7.25.x) and install the packages you normally run. The
capture only reads. It needs the REST service and a user with these policies:

```routeros
/user/group/add name=schema-capture policy=read,api,rest-api
/user/add name=schema-capture group=schema-capture password=CHOOSE-ONE
/ip/service/print where name=www-ssl
```

`www-ssl` must be enabled and have a certificate, see the
[REST API manual](https://manual.mikrotik.com/docs/developer-guides/rest-api/). Plain HTTP (`www`)
works too, but it sends the password unencrypted.

## 2. Capture

Run this from the root of the repository. Only the address and the file name change per device.

```bash
export ROS_HOSTURL=https://192.168.88.1
export ROS_USERNAME=schema-capture
printf 'Password: '; read -rs ROS_PASSWORD; export ROS_PASSWORD
export ROS_CA_CERTIFICATE=/path/to/ca.pem     # or, on a network you trust: export ROS_INSECURE=true
```

hAP:

```bash
go run ./tools/schema-drift -capture tools/schema-drift/fixtures/hap-ax2.json
```

RB5009:

```bash
go run ./tools/schema-drift -capture tools/schema-drift/fixtures/rb5009upr.json
```

CRS:

```bash
go run ./tools/schema-drift -capture tools/schema-drift/fixtures/crs326.json
```

The command prints one line per menu and then what to look at:

- **`board "..." is not in allowed-names.txt`**: nothing was written. If the text is the product name,
  add the line from the message to [../allowed-names.txt](../allowed-names.txt) and run it again. This
  happens once per model.
- **`withheld "property /interface/... some-name"`** or **`withheld "menu /interface/..."`**: the name is
  new to the sanitizer. A withheld menu was not read, and neither was anything below it. If it is a
  RouterOS name, add it to `allowed-names.txt` (a property as its name, a menu as its path) and run
  the capture again. If it comes from your network, do not add it and open an issue without quoting
  it: the capture should not have met it.
- **`... menus were not fully observed`** (exit code 1): the file is written and marks these menus as
  `unobserved`. Run it again, with `-timeout 5m` for a slow device. If a menu keeps failing, commit
  the file as it is and put the reason code in the pull request.
- **`/interface/ethernet shows no writable property`**: the user does not see the commands that write.
  Add `write` to the policies of the group, run the capture again, and note it in the pull request.

Then check that the result fits the board. Report it in the pull request when it does not:

- hAP: the package list has the Wi-Fi driver (`wifi-qcom`, `wifi-qcom-be`, `wifi-qcom-ac`,
  `wifi-mediatek` or `wireless`), and `/interface/wifi` or `/interface/wireless` is `observed`.
- RB5009 with PoE-out: `/interface/ethernet/poe` is `observed`.
- CRS: `/interface/ethernet/switch` and the menus below it are `observed`.

## 3. Compare and commit

```bash
go run ./tools/schema-drift -fixture tools/schema-drift/fixtures/hap-ax2.json -md /tmp/hap-ax2.md
go test ./tools/schema-drift -run TestCommittedFixtures
```

The report shows what the provider lacks (`missing`) and what the board does not have (`unsupported`).
`unsupported` is normal for hardware options. An attribute that is unsupported on every board can be a
wrong name in the provider.

The test fails for each property that no resource of its menu has. Add it to the provider, or put the
line that the test prints into [known-missing.txt](known-missing.txt) to record it as open work. The
test also fails when a line there is no longer needed.

Copy the lines from the test, not from the report. Some menus have two resources with different
attributes, for example `routeros_interface_ethernet_switch` and `routeros_interface_ethernet_switch_crs`.
The report compares each of them and shows `missing` also for a property that the other one has. The
test accepts such a property, and a line for it would be one that is not needed.

Read the JSON file once before you commit it. It must hold only the product name, the version, package
names, menu paths and property names. Commit it together with `allowed-names.txt` and
`known-missing.txt`. For a new RouterOS version capture the same board into the same file; the
difference in git then shows what changed.

Afterwards remove the user:

```routeros
/user/remove schema-capture
/user/group/remove schema-capture
```
