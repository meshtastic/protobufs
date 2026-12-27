# protoc-gen-fieldmeta

A `protoc`/`buf` plugin that turns the `(meshtastic.field_metadata)` custom field
option (see [`meshtastic/field_metadata.proto`](../../meshtastic/field_metadata.proto))
into a **static, reflection-free field-metadata registry** in a target language.

## Why a generator instead of runtime reflection

Field metadata (e.g. `diy_only`) is carried as a custom option, the same pattern
Google uses for [`google.api.field_behavior`](https://google.aip.dev/203). Custom
options can be read two ways: runtime descriptor reflection, or code generation.

Reflection (the [protovalidate](https://protovalidate.com/) model) only works on
runtimes that keep descriptors/options at runtime - Go, Python, C#, Java,
protobuf-es. It is **structurally impossible** on the runtimes Meshtastic cares
about most: nanopb (firmware) and Wire (KMP) strip options for size, and prost
(Rust) discards them. So the only mechanism that works for *every* consumer is
build-time code generation - which is also what Google's own SDK generators do
with `field_behavior`.

This plugin is the cross-language half of that. The KMP package generates the
same registry shape with a Wire `SchemaHandler` (Wire is not a `protoc` plugin
host); see [`packages/kmp/plugins/wire`](../../packages/kmp/plugins/wire).

## Output shape

Each target emits two layers, no reflection and no runtime cost:

1. **Typed accessors** for a known field - the everyday, autocomplete-friendly
   API (no magic strings or field tags). Swift is the exception: it has them for
   enum values only, and message fields go through the lookup. See
   [Why Swift has no typed field accessor](#why-swift-has-no-typed-field-accessor).
2. A **dynamic lookup** keyed by fully-qualified message name + field tag - an
   escape hatch for generic field walking, and the only key that is stable by
   contract.

| Target (`opt: target=`) | File | Accessor (primary) | Mechanism | Dynamic lookup |
| --- | --- | --- | --- | --- |
| `swift` | `FieldMetadataRegistry.swift` | enum values only - `preset.metadata` | instance property on an `extension` of the real enum | `FieldMetadataRegistry.get(type, tag)` |
| `rust` | `field_metadata_registry.rs` | `config::position_config::RX_GPIO` | standalone namespaced module | `get(type, tag)` |
| `typescript` | `meshtastic/field_metadata_registry.ts` | `Config.PositionConfig.rxGpio` | standalone namespace object | `get(type, tag)` |
| `python` | `meshtastic/field_metadata_registry.py` | `Config.PositionConfig.rx_gpio` | standalone nested classes | `get(type, tag)` |
| `c` (nanopb / firmware) | `meshtastic/field_metadata_registry.h` | - (no namespacing) | - | `meshtastic_field_metadata_get(type, tag)` |

Where the language supports extending the generated message type, the accessor
hangs directly off it: the sibling **Kotlin/Wire** handler
([`packages/kmp/plugins/wire`](../../packages/kmp/plugins/wire)) generates companion
extension properties named to match Wire's snake_case fields
(`Config.PositionConfig.rx_gpio`).
**Rust/TS/Python** use a self-contained namespace (their messages live in a
separate module, so there's no collision). Rust could instead use an inherent
`impl` on the prost types once the Rust generation pipeline is wired into this
repo; the standalone module is used until then.

### Why Swift has no typed field accessor

The shapes are deliberately not the same in every language, and assuming parity
and finding out at the call site is the failure worth avoiding:

- **enum values**: typed accessor everywhere - an instance property on the enum
  shadows nothing in either language.
- **message fields**: typed accessor in **Kotlin only**.
- **the dynamic lookup**: everywhere, and the only key stable by contract.

An accessor named after a field is only stable where the generated name *is* the
proto name. Wire keeps snake_case, so `Config.PositionConfig.rx_gpio` in Kotlin
means what the schema says. swift-protobuf renames -
`sx126x_rx_boosted_gain` becomes `sx126XRxBoostedGain`, `use_12h_clock` becomes
`use12HClock` - so a Swift accessor would be keyed on a name swift-protobuf
chooses rather than one this schema controls. The field tag is the only form that
is stable by contract, which is what the lookup takes.

It also collided outright. A `static var rxGpio` on `extension Config.PositionConfig`
competes with the message's own instance property of that name once the generated
types are in a different module from the consumer, which breaks writes
(`Config.PositionConfig(rxGpio: 3)`) at the call site. Kotlin has no equivalent
problem: the accessor is an extension on the companion, an instance receiver never
resolves to a companion member, and an extension never shadows a member.

> **`target=swift` assumes `option swift_prefix = "";`** (which every
> `meshtastic/*.proto` sets). The emitted `extension Config.LoRaConfig.ModemPreset`
> blocks use raw proto type paths; for a file *without* that option,
> swift-protobuf prefixes generated type names with the package name
> (`Meshtastic_Config`), so this plugin's extensions would reference types that
> don't exist. The pure-Swift sibling plugin derives names from swift-protobuf's
> own namer and is immune - the divergence is caught by the parity check in CI
> (`.github/workflows/field-metadata.yml`).

The plugin reads the option **dynamically** (no generated Go bindings) and is
generic over the contents of the `FieldMetadata` message: adding a scalar
attribute to `field_metadata.proto` requires no change here. The `FieldMetadata`
shape (struct/interface) is read from the schema so it stays in sync
automatically. Attributes must be scalar (bool / 32-bit int / float / string); a
non-scalar attribute (message/enum/bytes, or a repeated/map field), a 64-bit
integer kind, or a non-finite float value is a **hard error at generation time**
rather than producing meaningless, non-deterministic, or uncompilable output.

If a module doesn't define the extension (e.g. buf generates the option-free
`nanopb.proto` as its own module), the plugin emits nothing rather than failing.

### Enum values

`(meshtastic.enum_value_metadata)` attaches the same `FieldMetadata` to an enum
value, and those entries share the registry and key format with fields - keyed
`"<enum full name>#<value number>"`. A message and an enum cannot share a
fully-qualified name, so the two kinds cannot collide.

This is what gives a picker's options their display text, instead of every client
hand-maintaining its own copy of "Long Range - Fast" and "United States". It also
lets a bitfield field name the toggles that make it up: `position_flags` is a
single `uint32`, but its flags are values of `PositionFlags`, so the labels live
on the values rather than on the field.

`deprecated` is mirrored from an enum value's standard `[deprecated = true]`
option exactly as it is for fields, so values already marked deprecated surface
with no annotation at all.

The extension is optional - a schema defining only `field_metadata` still
generates.

### The `deprecated` attribute (mirrored, not annotated)

`FieldMetadata` has one attribute the schema author never sets by hand:
`deprecated`. The plugin populates it from the field's **standard**
`[deprecated = true]` option - the deprecation info that protobuf runtimes strip
and apps therefore can't read at runtime. So any field already marked
`[deprecated = true]` shows up in the registry (`deprecated: true`) with no
`(meshtastic.field_metadata)` annotation, and a field carrying both a custom
attribute and `[deprecated = true]` gets both. Setting `deprecated` by hand
inside the annotation is a **hard error at generation time** (in all three
generators) - it would create a second source of truth for the same fact. This
is the one attribute that costs a generator change (the sibling Kotlin/Wire and
pure-Swift generators mirror it identically); every other attribute remains a
schema-only addition.

## Build & test

```bash
go -C tools/protoc-gen-fieldmeta build ./...
go -C tools/protoc-gen-fieldmeta test ./...
```

## Parameters

| Parameter | Required | Effect |
| --- | --- | --- |
| `target` | yes | Output language: `c`, `python`, `typescript`, `rust`, `swift`. |
| `attributes` | no | `+`-separated attribute names (e.g. `sensitive` or `sensitive+diy_only`). Only these attributes are emitted; an entry that sets none of them is dropped. An empty or unknown name is an error. Default: all attributes. |
| `protobufs_version` | no | The protobufs version the bindings are generated from, stamped into one constant per target: `"2.8.3"` at a release tag, `"2.8.3+60.gc850826"` (commits past it, short hash, optional `.dirty`) past one. Anything else, or over 32 bytes, is an error. [`scripts/protobufs-version.sh`](../../scripts/protobufs-version.sh) prints the value for a checkout, empty when it has no tags. Default: empty. |

Any other parameter is an error, so a misspelled `attributes` can't silently
emit every attribute.

Every target emits the protobufs version constant, empty when the parameter is
absent, so a consumer can reference it unconditionally. Clients send it as
`ClientHello.protobufs_version`:

| Target | Constant |
| --- | --- |
| `c` | `meshtastic_PROTOBUFS_VERSION` |
| `python` | `PROTOBUFS_VERSION` |
| `typescript` | `PROTOBUFS_VERSION` (`FieldMeta.PROTOBUFS_VERSION` in the published package) |
| `rust` | `PROTOBUFS_VERSION` |
| `swift` | `FieldMetadataRegistry.protobufsVersion` |
| Kotlin (Wire handler) | `FieldMetadataRegistry.protobufsVersion`, a plain `val` so a consumer reads the artifact it resolved |

`protoc-gen-fieldmeta-swift` accepts `protobufs_version` too, with the same
validation and output.

With `attributes`, an entry is kept when it sets a selected attribute to any
value, `false` included. Read the attribute's value: a row existing doesn't mean
the attribute is true.

`attributes` is implemented by this plugin only. `protoc-gen-fieldmeta-swift`
rejects it.

## Integration

### TypeScript (this repo) - already wired

[`buf.gen.yaml`](../../buf.gen.yaml) invokes the plugin via `go run` (so CI needs
Go on `PATH` - GitHub-hosted runners include it; the publish workflow pins it via
`actions/setup-go`). The generated `field_metadata_registry.ts` is flattened into
`packages/ts/lib/` by the publish workflow and re-exported from
[`packages/ts/mod.ts`](../../packages/ts/mod.ts) under the `FieldMeta` namespace,
so consumers use `FieldMeta.Config.PositionConfig.rxGpio` and `FieldMeta.get(...)`.
The `FieldMeta` namespace keeps the accessor's `Config` object from colliding with
the `Config` message module.

### Firmware (nanopb / C)

In `meshtastic/firmware`'s `bin/regen-protos.sh`, build the plugin and add a
`--fieldmeta_out`. Firmware only needs `sensitive`, so it selects just that
attribute (see [Parameters](#parameters)):

```bash
FIELDMETA="$PWD/protoc-gen-fieldmeta"
go -C protobufs/tools/protoc-gen-fieldmeta build -o "$FIELDMETA" .
cd protobufs
../nanopb-0.4.9/generator-bin/protoc --experimental_allow_proto3_optional \
  --plugin=protoc-gen-fieldmeta="$FIELDMETA" \
  "--nanopb_out=-S.cpp -v:../src/mesh/generated/" \
  --fieldmeta_out=target=c,attributes=sensitive,protobufs_version="$(scripts/protobufs-version.sh)":../src/mesh/generated/ \
  -I=../protobufs meshtastic/*.proto
```

An empty `protobufs_version=` (a submodule without tags) leaves the constant empty.

### Apple (swift-protobuf)

> A pure-Swift implementation with byte-identical output also lives at
> [`tools/protoc-gen-fieldmeta-swift`](../protoc-gen-fieldmeta-swift) for
> consumers who prefer to keep their toolchain Go-free.

In `Meshtastic-Apple`'s `scripts/gen_protos.sh`:

```bash
go -C protobufs/tools/protoc-gen-fieldmeta build -o "$PWD/protoc-gen-fieldmeta" .
protoc --proto_path=./protobufs \
  --plugin=protoc-gen-fieldmeta="$PWD/protoc-gen-fieldmeta" \
  --swift_opt=Visibility=Public --swift_out=./MeshtasticProtobufs/Sources \
  --fieldmeta_out=target=swift:./Meshtastic/Model \
  ./protobufs/meshtastic/*.proto
```

The registry goes to the **app target**, not into `MeshtasticProtobufs` beside
the `.pb.swift` files. The `swift` target emits string attributes as
`String(localized:)` so they reach the app's string catalog, and extraction only
happens in a target that has one; a SwiftPM package does not.

### Python

In `meshtastic/python`'s `bin/regen-protobufs.sh`, alongside `--python_out`:

```bash
--fieldmeta_out=target=python:"${OUTDIR}"
```

(Build the plugin and pass `--plugin=protoc-gen-fieldmeta=...` as above.)

## Extension number / global registry

`field_metadata.proto` uses extension number **51001**, which is in the
[50000-99999 range protobuf reserves for in-house use](https://protobuf.dev/programming-guides/proto2/#customoptions),
valid as-is. Because this schema is public, we may optionally reserve a number
in the [global extension registry](https://github.com/protocolbuffers/protobuf/blob/main/docs/options.md)
to rule out collisions for third parties who import our options. Draft entry
(pick the next free number when submitting the upstream PR):

```
NN. Meshtastic / https://meshtastic.org / Extension: <assigned>
```

If a registered number is obtained, change the single `= 51001` in
`field_metadata.proto`; nothing else depends on the literal value.
