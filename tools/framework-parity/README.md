# The provider on terraform-plugin-framework, compared with SDKv2

Refs #113 and #114. v2.24.0 and older releases were made with terraform-plugin-sdk/v2. The provider no longer has it. The tests compare
the provider with records of what SDKv2 did, so that existing configurations and states keep working.

## Add or change a resource

The declaration of a resource is the same as before, see `internal/schema`.

- A new resource, block or attribute, and a changed or removed one, need a line in `sinceRecord`. See "A change after the record".
- `routeros/framework_lanes_test.go` has the names of v2.24.0. Each has an upgrade case in `routeros/framework_lane_<lane>_test.go`: an object
  that v2.24.0 made has an empty plan with the new code. If the test router cannot have the object, the call of `testLaneIsCovered` there
  has the reason instead. A new resource needs none, and does not go into these lists.
- Run the live tests over both transports: `gh workflow run module_testing.yml --ref BRANCH -f run='^TestAcc<tests of the resource>'`.
  With a filter everything runs in one job, which stops after 50 minutes. An upgrade case takes about 20 seconds. A run without a filter has
  the whole suite, with the upgrades in four parts for each RouterOS version.

### When a check fails

| what you see | why | what to do |
|---|---|---|
| `STALE <menu> <attribute>` at the end of a run: a read-only attribute, or a `Computed` one that is not configured, is one read behind after an update | the plan promised the old value, and Terraform holds the provider to it | `ComputedWhen: []string{"the attributes that change it"}` on the attribute (a configured value still wins), or `computedWhen(PropMacAddressRo, KeyInterface)` for a shared one. A counter or a state such as `running` goes into `staleIsFine` |
| the result of a command (`result_json`, `output`, `status`) is unknown in the plan of an update | every change runs the command again, and no read corrects a result that the plan has promised. `newCatalogAction` and `newAPI725Action` do this themselves | nothing. A resource with a `Read` that does nothing needs the same: `ComputedWhen` with every argument, on each read-only attribute that the update sets |
| an update does one more `print` | RouterOS answers a `set` over the native API without the entry, and over REST without a property that has no value, so `Apply` reads the attributes and blocks that were unknown in the plan and that the update did not set. A failed read is a warning, and the old values stay | nothing |
| a test sees the configured map or text after an apply, not the one of the router | Terraform refuses any other result | read before the comparison; the next plan must still be empty |
| "Provider produced inconsistent result after apply" for an attribute that is not in the configuration | the plan had a known value for it | `Computed: true` or `ComputedWhen` |
| `TestCheckResourceAttr` sees the configured text after the first apply (`secp256r1`), not the form of the router (`prime256v1`) | the same reason; the next refresh stores the form of the router | in the test, check the value in a second step with the same configuration. An `ImportStateVerify` straight after it needs the same step before it |
| `Attribute '...' not found` for a removed argument | the state has null, not `""` or `0` | `testCheckRemoved` in the test |
| "inconsistent result" for `.id` after an update | the update made another object | `OtherObjectWhen: []string{"the attributes that do it"}` on the resource |
| code tells `null` in the state from `""` (`GetRawState`) | SDKv2 stores `""` where the Framework stores null for an absent argument | decide with the configuration or with another attribute |
| an update depends on `HasChange` for a value that no router reported | the function sees the same view as with SDKv2, see "Planning" | compare `GetRawState` and `GetRawConfig` |
| `Invalid Attribute/Block Name`, `Invalid attribute name` | the Framework allows no name that begins with a digit | nothing for an attribute of a resource itself, see "Names that begin with a digit". In a block or a data source such a name is refused |

Never loosen a check to get a change through. `planDifferences` and `newSinceRelease` take a single attribute and a reason.

## The checks

| check | where | what it proves |
|---|---|---|
| schema | `TestSchemaIsTheReleasedOne` | names, types, blocks, flags, limits, versions and identities are those of v2.24.0, for **every** name |
| sensitive attributes | `TestNoFirstSensitiveAttribute` | no resource or data source of v2.24.0 gets its first sensitive attribute, which would break each output with the whole object. An exception needs a reason in `firstSensitiveIsFine` |
| plans | `TestPlansAreTheSame` | the same action and value as with SDKv2 in the plan for every attribute: new, changed, removed, empty, null |
| lives | `TestLivesAreTheSame` | create, change, change and plan with random configurations: plan the same action as SDKv2, send the same values and leave the same entry on the router of the tests |
| removals | `TestRemovalsAreTheSame` | the removal of an attribute, also in a block, leaves the same on the router as with SDKv2. A difference needs a reason in `removalDiffers` |
| failed updates | `TestFailedUpdatesAreTheSame` | after a refused update, or one whose reply got lost, the next one leaves the same on the router as with SDKv2, without a refresh, or what a successful update leaves. It tries every fourth change. `TestRefusedChangeOfTheRowIsTriedAgain`: the same for a change to another entry |
| refused destroy | `TestRefusedDestroyChangesNothing` | after a destroy that the router refused, the state and the record are as before, and an update or a second destroy does the same as without it |
| commands | `TestCommandsSaveTheResultOfEachRun` | every command saves the result of each run, keeps the last one after a failed run, and shows an unknown result only if the command runs |
| read-only attributes | `TestReadOnlyAttributesSettle` | if the router reports other values after an update, the state has the same ones as with SDKv2 after the next read |
| data sources | `TestDataSourcesAreTheSame` | each data source sends the same requests and gives the same answer as with SDKv2 |
| provider block | `TestProviderBlocksAreTheSame` | each provider block leads to the same errors and warnings, and to the same client |
| no SDKv2 | `TestSDKIsGone` | no file imports terraform-plugin-sdk or terraform-plugin-mux, and the provider binary has neither them nor terraform-plugin-testing |
| the plan during the apply | `TestKnownValuesStayInTheFinalPlan` | whatever an unknown argument turns out to be, the values that were known in the first plan stay the same, and the action does not change. The check does not reach two known exceptions, see the known differences |
| Terraform's rules | `refusedPlan`, `refusedResult`, `flagged` | no plan or result that Terraform refuses. The flag stands only on a plan that needs it, never on a result, and no change is lost where Terraform does not look |
| state | `TestUpgradeKeepsEveryValue` | the state of an older version still has each value after `UpgradeResourceState`, before any read |
| upgrade, live | `TestAccUpgrade<Lane>` | an object of v2.24.0 from the registry has an empty plan with the new code, also after an import by v2.24.0. The pilots also start from v2.23.0 |

`routeros/testdata/schema_v2.24.0.json.gz` is a record of the release. Nothing generates it anew.

### The records of SDKv2

- `routeros/testdata/sdkv2_record.json.gz`: each input of the checks plans, lives, removals, failed updates, commands, read-only attributes and a
  few of single resources, and what SDKv2 did with it. Each resource in it names the commit that it was made from.
- `routeros/testdata/sdkv2_record_served.json.gz`: the requests and answers of SDKv2 for each data source and for the provider block.

Both come from SDKv2 only. An intended difference is in a list beside its test, never in the record.

**Nothing can make them again**, because SDKv2 is gone. `TestSDKRecordIsUnchanged` has their SHA-256. If a comparison fails, look at the
provider and at `sinceRecord`, not at the record. The code that made them, and the commits that
the records name, are in the branch of pull request #253: `git fetch origin refs/pull/253/head`. Only `routeros_interface_ethernet` was
recorded once more after it, from 1c9293b8. That commit is in the history of pull request #255: `git fetch origin refs/pull/255/head`.

### A change after the record

`sinceRecord` in `routeros/framework_since_record_test.go` names what is not as in the record. If an entry is missing, a test fails
and prints the line to add.

- **A new attribute, block or resource** needs one line. One for a block or a resource is also for all that is in it:

  ```go
  "routeros_ip_pool example": {kind: isNew, reason: "RouterOS 7.27 has it"},
  ```

  `TestNewSinceRecord` then checks it by itself: it reaches the router, a second plan is empty, a change, a removal, an import and
  an update that the router refused. A read-only one has to follow the router, and a write-only one is never in the plan or the state.
  - If the resource refuses the values of the test, the message asks for two others:
    `samples: []cty.Value{cty.StringVal("on"), cty.StringVal("off")}`. In a new block or resource, the attribute gets its own line for them.
  - If the test cannot check it, as in a command or if it needs another argument (`RequiredWith`), write a test and name it:
    `test: "TestExample"`.
  - If `TestLivesAreTheSame` shows an update of the new attribute where SDKv2 has none, the router already has a value that no
    configuration knows, so users see a change after an upgrade. `AlwaysPresentNotUserProvided` as `DiffSuppressFunc` hides it.
  - The test does not know which other arguments change a read-only attribute. Say so with `ComputedWhen`.
  - It does not see a new attribute that gives another one a permanent change, or a `DiffSuppressFunc` that hides a removal. Test these.
- **A changed attribute** needs an entry of the kind `isChanged`, with `was`, which makes the old declaration from the new one. The
  comparisons still use the old one, and `TestNewSinceRecord` checks the new one.
- **A removed attribute or resource** needs an entry of the kind `isRemoved` with the `release` that no longer has it, and `was` for an
  attribute.
- **A change of a data source** is not in the record. It needs a reason in `newSinceRelease` in `routeros/framework_parity_test.go`.
- **A new case for an old resource** is a test of its own, with a fixed expectation. Do not add it to the comparisons: their inputs have
  to stay the recorded ones.

### Unknown and old values

A value can go wrong between the plan, the apply and the read: the plan promises an old one, the update sends a zero for an
unknown one, or the state keeps an old one. The checks cover this path as follows, over the native API and REST:

| situation | sent to the router | in the plan and the state |
|---|---|---|
| changed, removed or unchanged attribute | `TestLivesAreTheSame` | `TestPlansAreTheSame`, `TestReadOnlyAttributesSettle` |
| a removed attribute with `reset_removed_attributes` | `TestLivesAreTheSame` | `TestReadOnlyAttributesSettle`, `TestResetMakesComputedWhenUnknown` |
| another row (`OtherObjectWhen`) | `TestOtherRowGetsNoZeroValues` for every row selector, `TestLivesAreTheSame` with two rows | `TestOtherRowKeepsNoReportedValue` |
| `ComputedWhen` | `TestLivesAreTheSame` | `TestVlanMacAddressFollowsTheInterface`, `TestApplyReadsWhatTheUpdateDidNotSet`, also after a failed read; in a block that the update adds `TestUnknownValueInBlockIsRead` |
| a command that runs again | `TestCommandsSaveTheResultOfEachRun` | the same, also after a failed run |

What no check covers:

- Which attribute depends on which one: only the router knows. `STALE` shows it if a test of the resource makes the router
  report the new value.
- `SetNewComputed` in a `CustomizeDiff`: the function gets a zero value for such an attribute, as with SDKv2. No
  general check covers it, only the tests of the resources: `routeros_file`, `routeros_container_mounts`,
  `routeros_system_certificate_acme`, `routeros_interface_wireguard`, `routeros_ipv6_address` and `routeros_tool_romon`.
- A read-only attribute in a block that already exists: `ComputedWhen` and `STALE` do not work there, so it is old until the
  next refresh.
- A `CustomizeDiff` that looks at a removed attribute runs before its reset, as with SDKv2.
- A failed update of a resource with more than one command, or of one that is in `noUpdateInLifeTest` or `notInLifeTest`, and an ID that
  changes with the row.
- `TestLivesAreTheSame` runs only a few random configurations for each resource, so it can miss a removal that differs.
  `TestRemovalsAreTheSame` removes each attribute for that reason, but with one value for each, or both of a bool. It does not test an explicit
  empty value such as `x = ""`, commands, what a replacement sends, and what is in `removalNotReached` or `notInLifeTest`.
- Attributes that an update of the test router does not reach: see `noUpdateInLifeTest`, `noReadOnlyChange` and `notInLifeTest`.

Known differences, found with more random configurations than the tests run:

| resource | SDKv2 | Framework |
|---|---|---|
| `routeros_interface_ipip`, `allow_fast_path` removed with an `ipsec_secret` and a reset | sends both, although they exclude each other | error before the update |
| `routeros_routing_bgp_vpn`, `filter_chain = ""` in a block | sends nothing | sends the empty value |
| `routeros_interface_ethernet_switch` for a switch that does not exist | no error, and no object in the state | "the object is gone after the create" |
| an update leads to another row, and the read after it fails | read-only attributes keep the values of the old row | they are null until the next refresh. The old ones could stay for ever if the new row does not print them |
| a refused update that removes a text, and no refresh after it | the state has `""`, so the router keeps the old text | the state keeps the text, so the next plan removes it again |
| a command whose reply lacks a text such as `status` | `""` | null |
| `routeros_system_clock`, the first `time` or `date` after an import and an update of another argument | writes it to the router, because that update stored the clock of the router as the applied value | records it with a warning and does not write it |

An unknown argument that decides about a replacement can turn the update of the first plan into a replacement during the apply,
which Terraform refuses: `interface` of `routeros_tool_romon_port` if it becomes `all`, and `expected_tls_fingerprint` of
`routeros_mac_bootstrap` if it does not match. The decision is in their `CustomizeDiff`:
v2.24.0 plans the same.

A set of blocks finds the prior block by its configured values, so with an unknown one in it the final plan can differ. The only
such blocks are `sign` and `sign_via_scep` of `routeros_system_certificate`, which always replace.

## How it works

**The declarations.** `internal/schema` has our own `Schema`, `Resource`, `ResourceData`, `ResourceDiff` and
`Set`. They have the names and the meaning of the SDKv2 types that this provider used, and do not import SDKv2.
`internal/diag`, `validation`, `customdiff` and `retry` do the same for the helpers. `internal/fwadapter` serves a declaration with the
Framework: one generic resource and one generic data source, which leave every decision to `internal/schema`.

**Planning** (`internal/schema/plan.go`). Terraform allows less from the Framework than from SDKv2. The planned value has to
be the configured one, or the prior one if both are not null, or anything if the attribute is Computed and not configured.
A known planned value must come back unchanged from the apply.

1. An Optional attribute is announced as Optional and Computed, unless it is write-only. Only this allows a prior `""`, `0`
   or `false` to stay where the configuration has nothing. It is the only general difference in the schema.
2. Configured: the prior value if `DiffSuppressFunc` or `StateFunc` takes both for the same, or if the state has nothing and
   the configuration an empty value. Else the configured one.
3. Not configured: the default; else the prior value if the attribute is Computed or suppressed, or the value is empty; else
   null. For a new object it is unknown if the router fills it in, that is, if it is Computed or suppressed.
4. Read-only: the prior value; unknown for a new object, after `SetNewComputed`, and with `ComputedWhen`.
5. After a successful apply the planned value wins over the one that the router printed. The next read finds the difference,
   and the next plan shows it. After an error the state is what the function left.
6. `ForceNew` replaces if the value really changes. null and an empty value are the same here.
7. Each value depends only on its own prior and configured value, also inside a list of objects or a map. Terraform plans again
   during the apply, when everything is known, and a value that was known before must be the same then. If a
   `DiffSuppressFunc` looks at another argument that is still unknown, and the answer matters, the value is unknown too. So is
   a map with an unknown element, as with SDKv2.

A null element of a map is none, also in a state that has one.

If `DiffSuppressFunc` accepts a configured value although the state has none, an update plans it as unknown, so that the apply can
save it. Example: after an import, `mountlists` of `routeros_container` holds what the configuration calls `mounts`. Without another
change the plan is empty.

The same goes for a configured empty value that `DiffSuppressFunc` does not take for none, such as `contents = ""` of an imported file.
Neither is an update on its own.

A known side effect: `group_master = "none"` and `group_authority = "none"` of `routeros_interface_vrrp` show "(known after apply)" in
each update of another argument, if the state has `""` for them. SDKv2 shows `""`. The commands are the same. To leave out a state
with `""` is no way out: SDKv2 leaves `""` for `envlist` of a container too, and its later removal would then plan nothing.
See `TestContainerFormerNameThatWasEmptied`.

**Values that mean the same.** After an import by v2.24.0 the state has no comment, and the configuration has `comment = ""`.
SDKv2 plans nothing for it, but Terraform refuses the null of the state in a plan of the Framework. It is the same for a list
of objects or a map where the plan has some values from the state and others from the configuration. For such a plan
`routerServer` sets `UnsafeToUseLegacyTypeSystem`, which SDKv2 sets on every plan:

- Only an update has it, or a plan that changes nothing, and only if Terraform would refuse the plan without it
  (`Resource.IsStrict`).
- The flag hides that a planned value is not the configured one. So the tests look themselves: `flagged` accepts an empty
  value for none, and a value that `DiffSuppressFunc` or `StateFunc` takes for the same. Any other difference fails.
- The answer to an apply never has the flag. Terraform still refuses a result that differs from a known planned value.

**Blocks** stay blocks. Terraform forbids a planned block that is not configured, so a block that is Optional *and Computed*
(`output` of the BGP connection and template) becomes an attribute of the same type. The block syntax still works for it, see
[Attributes as Blocks](https://developer.hashicorp.com/terraform/language/attr-as-blocks).

**`routerServer`** stands around the Framework and works on the protocol: the record of what the configuration sets, the
resets, the warning before a destroy, the check for `hosturl`, the generated configuration, and the limits of blocks, which
the Framework does not announce. It alone uses the private data. The Framework cannot decode what SDKv2 or `routerServer`
stored there, so `privateFilter` hides it.

**Names that begin with a digit** (`internal/fwadapter/digits.go`), such as `3gpp_raw`: the Framework refuses them, but only in
its answer to `GetProviderSchema`. There the resource announces `_3gpp_raw`, and `routerServer` puts the real name back. All other calls
have the real name. The Framework does not document this, so `TestDigitNames` and
`TestUpgradeKeepsEveryValue` make the calls of a resource and fail if a new version checks the names there.
Only the JSON syntax can set such an attribute, so its upgrade case has a `jsonOverride`.

**State.** Same types, names and schema version, so the state of v2.24.0 loads as it is. There were never state upgraders: a
lower version is read with the current schema.

**A new object** can show "(known after apply)" for an argument that is not configured, where SDKv2 showed nothing. A
`count` or `for_each` that depends on such an attribute of a new object no longer plans. That belongs in the release notes.

**An update** shows "(known after apply)" for each attribute with `ComputedWhen` as soon as one of its arguments changes, even
if the value stays the same in the end. Then a `for_each` on it no longer plans, and an argument with `ForceNew` that gets it
plans a replacement of its resource. So `ComputedWhen` lists only arguments that can really change the value, and an attribute
that people reference, such as a name or an address, deserves the most care.
