# Moving resources from terraform-plugin-sdk to terraform-plugin-framework

## Design

**One declaration, two engines.** `internal/schema` has our own `Schema`, `Resource`, `ResourceData`, `ResourceDiff` and
`Set`. They have the names, fields and meaning of the SDK types that this provider uses, and nothing else, and they do not
import the SDK. `internal/diag`, `internal/validation`, `internal/customdiff` and `internal/retry` do the same for the
helpers. All 271 resources and 33 data sources are declared with these types from the start: only the import lines change.

Two adapters read a declaration:

| | used for | removed by #114 |
|---|---|---|
| `internal/sdkadapter` | names not moved yet: builds an SDK resource, its functions get our `ResourceData` around the one of the SDK | yes |
| `internal/fwadapter` | moved names: one generic framework resource and one generic data source | no |

So a **move is one line**: the name goes into the list of a lane. The declaration, the serializer, CRUD, import, resets,
redaction, catalogs, version checks and the tools read one kind of schema, whichever engine serves the resource.

Why not a second set of helpers with framework attributes? It would need a copy of the serializer and of about 1,100
suppressions while both live, six lanes would edit it at once, and every resource would be written anew.

**Planning.** Terraform allows less from a framework provider than from the SDK. The value planned for an attribute must be
the configured one, or the prior one, or anything if the attribute is Computed and not configured. After an apply every
planned value that was known must come back unchanged. The engine keeps to that:

1. Every Optional attribute is announced as Optional and Computed, except a write-only one. This is the only planned
   difference in the schema. It allows a prior `""`, `0` or `false` to stay without a difference to an absent argument.
2. Configured: the prior value if `DiffSuppressFunc` calls both the same, else the configured value.
3. Not configured: the `Default`; else the prior value if it is empty or suppressed; else null. For a new object it is
   unknown if there is a suppression (the router fills it in), and null if there is none.
4. Read-only: the prior value, unknown for a new object. `CustomizeDiff` with `SetNewComputed`, or `ComputedWhen`, makes it
   unknown in an update.
5. After an apply the planned value wins over the one the router printed. A real difference shows in the next plan, where
   the SDK showed it too.
6. `ForceNew` gives RequiresReplace if the planned value differs from the prior one.

**Blocks** stay blocks. Terraform forbids a planned block that is not configured, so an Optional *and Computed* block (only
`output` of the BGP connection and template) becomes an attribute of the same type, which still takes the block syntax.

**State.** Same types, same names, same schema version, so the state of v2.23.0 loads as it is. There were never state
upgraders: a lower version is read with the current schema.

**Resets, `hosturl` check, generated configuration.** They work on the protocol, not on the SDK. They move from the SDK
server to a wrapper around the whole mux (`routerServer`, protocol 6), so they serve both engines.

**Registration.** `routeros/framework_lane_<lane>.go` holds the names of a lane. The SDK map drops them. A test fails for a
name that is in two lanes or in none of the maps.

**Parity.** `testdata/v2.23.0.json` is the schema of the released provider. The offline test compares every name with it.
The live test creates objects with v2.23.0 from the registry and needs an empty plan from the new code, over API and REST.
