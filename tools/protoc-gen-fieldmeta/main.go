// Command protoc-gen-fieldmeta is a protoc/buf plugin that reads the
// (meshtastic.field_metadata) custom field option from the schema and emits a
// static, reflection-free "field metadata registry" in a target language.
//
// It is the cross-language companion to the Kotlin/Wire SchemaHandler used by
// the KMP package: both turn the same proto option into a static table keyed by
// fully-qualified message name and field tag, so every consumer - including
// runtimes that strip options at runtime (nanopb/C, prost/Rust, Wire) - can
// query field metadata with no descriptor reflection and no runtime cost.
//
// The plugin reads the option DYNAMICALLY via protoreflect, so it needs no
// generated Go bindings and stays generic over the contents of the
// FieldMetadata message: adding a scalar attribute to field_metadata.proto
// requires no change here.
//
// Usage (buf.gen.yaml local plugin):
//
//   - local: protoc-gen-fieldmeta
//     out: <dir>
//     opt: target=c            # one of: c, python, typescript, rust, swift
//
// Optional `attributes=a+b` emits only the named FieldMetadata attributes and
// drops entries that set none of them (e.g. `target=c,attributes=sensitive`).
//
// Optional `protobufs_version=<v>` stamps the protobufs version the bindings
// were generated from into one constant per target: "2.8.3" at a release tag,
// "2.8.3+60.gc850826" (commits past it, short hash, optional ".dirty") past
// one. scripts/protobufs-version.sh prints the value. Absent means empty.
package main

import (
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"sort"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
	"google.golang.org/protobuf/types/pluginpb"
)

// fieldMetadataExtension is the fully-qualified name of the custom option that
// carries field metadata. Defined in meshtastic/field_metadata.proto.
const fieldMetadataExtension protoreflect.FullName = "meshtastic.field_metadata"

// enumValueMetadataExtension is the same metadata attached to an enum value. Kept
// optional: a schema may define field_metadata without it.
const enumValueMetadataExtension protoreflect.FullName = "meshtastic.enum_value_metadata"

// deprecatedAttr is the FieldMetadata attribute mirrored from a field's standard
// (google.protobuf.FieldOptions) `deprecated` bit. It is generator-managed: we
// set it from that standard option rather than from the custom annotation, so
// existing `[deprecated = true]` fields flow into the registry with no per-field
// annotation. The FieldMetadata message declares a matching `deprecated` field
// so it shows up in every emitted/generated type (see field_metadata.proto).
const deprecatedAttr = "deprecated"

// schemaField describes one attribute of the FieldMetadata message (e.g.
// diy_only: bool). Read from the schema so typed-struct targets (C/Rust/Swift)
// stay in sync as attributes are added.
type schemaField struct {
	Name string
	Kind protoreflect.Kind
}

// metaField is one attribute value actually set on an annotated field.
type metaField struct {
	Name  string
	Value any // bool | float64 | int64 | string
}

// entry is one annotated field or enum value. For an enum value the three
// "message"/"field" names below carry the enum's equivalents: MessageType is the
// enum's full name, FieldName is the value's name, and Tag is its number. The
// shapes are identical, so one registry and one key format serve both.
type entry struct {
	Kind        entryKind
	MessageType string   // fully-qualified, e.g. "meshtastic.Config.PositionConfig"
	TypePath    []string // package-relative path, e.g. ["Config", "PositionConfig"]
	FieldName   string   // proto field or enum value name, e.g. "rx_gpio"
	Tag         int32    // field number, or enum value number
	Fields      []metaField
}

type entryKind int

const (
	kindField entryKind = iota
	kindEnumValue
)

// emitter renders the collected schema + entries into one generated file.
type emitter func(schema []schemaField, entries []entry, protobufsVersion string) (filename, content string)

// maxProtobufsVersionLen matches ClientHello.protobufs_version's max_size (33 with the NUL).
const maxProtobufsVersionLen = 32

var protobufsVersionPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(\+(0|[1-9][0-9]*)\.g[0-9a-f]{7,12}(\.dirty)?)?$`)

// validateProtobufsVersion accepts empty, "X.Y.Z" or "X.Y.Z+N.g<hex>[.dirty]",
// so a Maven snapshot name or a branch slug can never reach the generated constant.
func validateProtobufsVersion(v string) error {
	if v == "" {
		return nil
	}
	if len(v) > maxProtobufsVersionLen {
		return fmt.Errorf("parameter 'protobufs_version=%s': longer than %d bytes", v, maxProtobufsVersionLen)
	}
	if !protobufsVersionPattern.MatchString(v) {
		return fmt.Errorf("parameter 'protobufs_version=%s': want X.Y.Z or X.Y.Z+N.g<7-12 hex>[.dirty]", v)
	}
	return nil
}

var emitters = map[string]emitter{
	"c":          emitC,
	"python":     emitPython,
	"typescript": emitTypeScript,
	"rust":       emitRust,
	"swift":      emitSwift,
}

func main() {
	in, err := io.ReadAll(os.Stdin)
	if err != nil {
		fail(fmt.Errorf("reading CodeGeneratorRequest: %w", err))
	}
	var req pluginpb.CodeGeneratorRequest
	if err := proto.Unmarshal(in, &req); err != nil {
		fail(fmt.Errorf("unmarshaling CodeGeneratorRequest: %w", err))
	}

	resp, err := generate(&req)
	if err != nil {
		resp = &pluginpb.CodeGeneratorResponse{Error: proto.String(err.Error())}
	}
	out, err := proto.Marshal(resp)
	if err != nil {
		fail(fmt.Errorf("marshaling CodeGeneratorResponse: %w", err))
	}
	if _, err := os.Stdout.Write(out); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "protoc-gen-fieldmeta:", err)
	os.Exit(1)
}

func generate(req *pluginpb.CodeGeneratorRequest) (*pluginpb.CodeGeneratorResponse, error) {
	params := parseParameter(req.GetParameter())
	// Reject unknown keys: a misspelled `attributes` would otherwise silently
	// emit every attribute.
	var unknownParams []string
	for k := range params {
		if k != "target" && k != "attributes" && k != "protobufs_version" {
			unknownParams = append(unknownParams, k)
		}
	}
	if len(unknownParams) > 0 {
		sort.Strings(unknownParams)
		return nil, fmt.Errorf("unknown parameter(s) %s (known: target, attributes, protobufs_version)", strings.Join(unknownParams, ", "))
	}
	protobufsVersion := params["protobufs_version"]
	if err := validateProtobufsVersion(protobufsVersion); err != nil {
		return nil, err
	}
	target := params["target"]
	if target == "" {
		return nil, fmt.Errorf("missing required parameter 'target' (one of: c, python, typescript, rust, swift)")
	}
	emit, ok := emitters[target]
	if !ok {
		return nil, fmt.Errorf("unknown target %q (one of: c, python, typescript, rust, swift)", target)
	}

	files, err := protodesc.NewFiles(&descriptorpb.FileDescriptorSet{File: req.GetProtoFile()})
	if err != nil {
		return nil, fmt.Errorf("building descriptors: %w", err)
	}

	extType := findExtension(files, fieldMetadataExtension)
	if extType == nil {
		// This module doesn't define the field_metadata extension (e.g. buf
		// generates the option-free nanopb.proto as its own module), so there is
		// nothing to emit. Returning no files - rather than erroring - keeps the
		// plugin safe to run across a whole workspace.
		return &pluginpb.CodeGeneratorResponse{
			SupportedFeatures: proto.Uint64(uint64(pluginpb.CodeGeneratorResponse_FEATURE_PROTO3_OPTIONAL)),
		}, nil
	}

	// Resolver that knows our extensions, used to re-decode each field's options
	// (built once; see readMetadata for why the round-trip is required).
	resolver := new(protoregistry.Types)
	if err := resolver.RegisterExtension(extType); err != nil {
		return nil, fmt.Errorf("registering %s extension: %w", fieldMetadataExtension, err)
	}
	// Optional: a schema carrying only field_metadata still generates.
	enumExtType := findExtension(files, enumValueMetadataExtension)
	if enumExtType != nil {
		if err := resolver.RegisterExtension(enumExtType); err != nil {
			return nil, fmt.Errorf("registering %s extension: %w", enumValueMetadataExtension, err)
		}
	}

	// Only scan the files this invocation was asked to generate for, so we skip
	// google/protobuf/descriptor.proto, nanopb.proto, etc.
	toGen := make(map[string]bool, len(req.GetFileToGenerate()))
	for _, f := range req.GetFileToGenerate() {
		toGen[f] = true
	}

	var entries []entry
	var collectErr error
	files.RangeFiles(func(fd protoreflect.FileDescriptor) bool {
		if len(toGen) > 0 && !toGen[fd.Path()] {
			return true
		}
		if collectErr = collectMessages(fd.Messages(), extType, enumExtType, resolver, &entries); collectErr != nil {
			return false
		}
		if collectErr = collectEnums(fd.Enums(), enumExtType, resolver, &entries); collectErr != nil {
			return false
		}
		return true
	})
	if collectErr != nil {
		return nil, collectErr
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].MessageType != entries[j].MessageType {
			return entries[i].MessageType < entries[j].MessageType
		}
		return entries[i].Tag < entries[j].Tag
	})

	if err := checkDuplicateLabels(entries); err != nil {
		return nil, err
	}
	if err := checkFiniteFloats(entries); err != nil {
		return nil, err
	}

	schema, err := fieldMetadataSchema(extType)
	if err != nil {
		return nil, err
	}
	if sel, ok := params["attributes"]; ok {
		if schema, entries, err = selectAttributes(schema, entries, sel); err != nil {
			return nil, err
		}
	}
	filename, content := emit(schema, entries, protobufsVersion)

	return &pluginpb.CodeGeneratorResponse{
		SupportedFeatures: proto.Uint64(uint64(pluginpb.CodeGeneratorResponse_FEATURE_PROTO3_OPTIONAL)),
		File: []*pluginpb.CodeGeneratorResponse_File{{
			Name:    proto.String(filename),
			Content: proto.String(content),
		}},
	}, nil
}

// selectAttributes narrows the schema and entries to the "+"-separated attribute
// names in sel, keeping schema order. An entry left with no attribute set is
// dropped, so a size-constrained target carries only the rows it can use.
// "Set" means present, not true: an explicit `sensitive: false` keeps its row
// with `.sensitive = false`, so consumers must read the value.
func selectAttributes(schema []schemaField, entries []entry, sel string) ([]schemaField, []entry, error) {
	want := map[string]bool{}
	for _, name := range strings.Split(sel, "+") {
		if name = strings.TrimSpace(name); name == "" {
			return nil, nil, fmt.Errorf("parameter 'attributes' has an empty attribute name in %q", sel)
		}
		want[name] = true
	}

	var keptSchema []schemaField
	known := make([]string, 0, len(schema))
	for _, sf := range schema {
		known = append(known, sf.Name)
		if want[sf.Name] {
			keptSchema = append(keptSchema, sf)
			delete(want, sf.Name)
		}
	}
	if len(want) > 0 {
		unknown := make([]string, 0, len(want))
		for name := range want {
			unknown = append(unknown, name)
		}
		sort.Strings(unknown)
		return nil, nil, fmt.Errorf("parameter 'attributes': unknown attribute(s) %s (known: %s)",
			strings.Join(unknown, ", "), strings.Join(known, ", "))
	}

	keep := make(map[string]bool, len(keptSchema))
	for _, sf := range keptSchema {
		keep[sf.Name] = true
	}
	var keptEntries []entry
	for _, e := range entries {
		var fields []metaField
		for _, f := range e.Fields {
			if keep[f.Name] {
				fields = append(fields, f)
			}
		}
		if len(fields) > 0 {
			e.Fields = fields
			keptEntries = append(keptEntries, e)
		}
	}
	return keptSchema, keptEntries, nil
}

// findExtension resolves the field_metadata extension descriptor from the
// schema and wraps it as a dynamic ExtensionType (no generated bindings needed).
// Returns nil if the extension isn't defined in this invocation's schema.
func findExtension(files *protoregistry.Files, name protoreflect.FullName) protoreflect.ExtensionType {
	var found protoreflect.ExtensionDescriptor
	files.RangeFiles(func(fd protoreflect.FileDescriptor) bool {
		exts := fd.Extensions()
		for i := 0; i < exts.Len(); i++ {
			if e := exts.Get(i); e.FullName() == name {
				found = e
				return false
			}
		}
		return true
	})
	if found == nil {
		return nil
	}
	return dynamicpb.NewExtensionType(found)
}

// fieldMetadataSchema returns the FieldMetadata message's attributes in field
// order, read from the extension's message type. It enforces the scalar-only
// contract: a non-scalar attribute (message/enum/bytes/group, or a repeated/map
// field) is a hard error, since the emitters would otherwise render meaningless
// and non-deterministic values (e.g. pointer addresses) into checked-in output.
//
// 64-bit integer kinds are rejected too. The typed targets declare int64 and
// TypeScript's number holds 53 bits, so a uint64 above 2^63 would wrap and a
// value above 2^53 would lose precision on the way through; a 32-bit kind is
// rendered exactly by every target, and nothing a UI hint carries needs more.
func fieldMetadataSchema(extType protoreflect.ExtensionType) ([]schemaField, error) {
	md := extType.TypeDescriptor().Message()
	if md == nil {
		return nil, nil
	}
	fields := md.Fields()
	out := make([]schemaField, 0, fields.Len())
	for i := 0; i < fields.Len(); i++ {
		f := fields.Get(i)
		if f.IsList() || f.IsMap() || !isScalarKind(f.Kind()) {
			return nil, fmt.Errorf(
				"%s.%s: field_metadata attributes must be scalar (bool / 32-bit int / float / string); got %v (repeated=%t, map=%t)",
				md.FullName(), f.Name(), f.Kind(), f.IsList(), f.IsMap())
		}
		if is64BitIntKind(f.Kind()) {
			return nil, fmt.Errorf(
				"%s.%s: 64-bit integer attributes are not supported (TypeScript's number cannot hold a %v exactly); use a 32-bit kind",
				md.FullName(), f.Name(), f.Kind())
		}
		out = append(out, schemaField{Name: string(f.Name()), Kind: f.Kind()})
	}
	return out, nil
}

func isScalarKind(k protoreflect.Kind) bool {
	switch k {
	case protoreflect.BoolKind, protoreflect.StringKind, protoreflect.DoubleKind, protoreflect.FloatKind:
		return true
	}
	return isIntKind(k)
}

func is64BitIntKind(k protoreflect.Kind) bool {
	switch k {
	case protoreflect.Int64Kind, protoreflect.Uint64Kind, protoreflect.Sint64Kind,
		protoreflect.Fixed64Kind, protoreflect.Sfixed64Kind:
		return true
	}
	return false
}

// checkFiniteFloats rejects NaN and infinite float attributes. min_value and
// max_value are UI bounds, and an open side is expressed by leaving the attribute
// unset; no target spells a non-finite literal the way strconv renders one
// ("NaN", "+Inf"), so the output would not compile.
func checkFiniteFloats(entries []entry) error {
	var problems []string
	for _, e := range entries {
		for _, f := range e.Fields {
			if v, ok := f.Value.(float64); ok && (math.IsNaN(v) || math.IsInf(v, 0)) {
				problems = append(problems, fmt.Sprintf("%s.%s: %s is %v", e.MessageType, e.FieldName, f.Name, v))
			}
		}
	}
	if len(problems) == 0 {
		return nil
	}
	sort.Strings(problems)
	return fmt.Errorf("float attributes must be finite (leave a bound unset instead):\n  %s", strings.Join(problems, "\n  "))
}

func collectMessages(msgs protoreflect.MessageDescriptors, extType, enumExtType protoreflect.ExtensionType, resolver *protoregistry.Types, out *[]entry) error {
	for i := 0; i < msgs.Len(); i++ {
		md := msgs.Get(i)
		// Package-relative path, e.g. meshtastic.Config.PositionConfig -> [Config, PositionConfig].
		rel := strings.TrimPrefix(string(md.FullName()), string(md.ParentFile().Package())+".")
		typePath := strings.Split(rel, ".")
		fields := md.Fields()
		for j := 0; j < fields.Len(); j++ {
			f := fields.Get(j)
			mf := readMetadata(f, extType, resolver)
			// `deprecated` is generator-managed: it mirrors the field's standard
			// option, and a hand-set value in the annotation is rejected rather
			// than merged - the generators would otherwise disagree about it (the
			// Swift plugin reads only the standard option), and the schema would
			// carry two sources of truth for the same fact.
			for _, a := range mf {
				if a.Name == deprecatedAttr {
					return fmt.Errorf(
						"%s.%s: the %q attribute is generator-managed and cannot be set in (meshtastic.field_metadata); mark the field `[deprecated = true]` instead and it is mirrored automatically",
						md.FullName(), f.Name(), deprecatedAttr)
				}
			}
			if fieldIsDeprecated(f) {
				mf = upsertBool(mf, deprecatedAttr, true)
			}
			if len(mf) == 0 {
				continue
			}
			*out = append(*out, entry{
				Kind:        kindField,
				MessageType: string(md.FullName()),
				TypePath:    typePath,
				FieldName:   string(f.Name()),
				Tag:         int32(f.Number()),
				Fields:      mf,
			})
		}
		if err := collectEnums(md.Enums(), enumExtType, resolver, out); err != nil { // nested enums
			return err
		}
		if err := collectMessages(md.Messages(), extType, enumExtType, resolver, out); err != nil { // nested message types
			return err
		}
	}
	return nil
}

// readMetadata returns the set attributes of the field_metadata option on a
// field, or nil if the field carries no such option.
//
// buf/protoc hand the plugin FieldOptions with our custom extension left as an
// UNKNOWN field - the standard descriptor types parsed from the request don't
// know it, so protodesc.NewFiles cannot resolve it. We therefore re-decode the
// options with a resolver that knows the extension before reading it. (The
// resolver is built once and passed in.)
func readMetadata(f protoreflect.FieldDescriptor, extType protoreflect.ExtensionType, resolver *protoregistry.Types) []metaField {
	opts := f.Options()
	if opts == nil {
		return nil
	}
	raw, err := proto.Marshal(opts)
	if err != nil {
		return nil
	}
	reopts := &descriptorpb.FieldOptions{}
	if err := (proto.UnmarshalOptions{Resolver: resolver}).Unmarshal(raw, reopts); err != nil {
		return nil
	}
	return decodeMetadata(reopts.ProtoReflect(), extType)
}

// readEnumValueMetadata is readMetadata for an enum value. Same re-decode dance,
// against EnumValueOptions and the enum_value_metadata extension.
func readEnumValueMetadata(v protoreflect.EnumValueDescriptor, extType protoreflect.ExtensionType, resolver *protoregistry.Types) []metaField {
	opts := v.Options()
	if opts == nil {
		return nil
	}
	raw, err := proto.Marshal(opts)
	if err != nil {
		return nil
	}
	reopts := &descriptorpb.EnumValueOptions{}
	if err := (proto.UnmarshalOptions{Resolver: resolver}).Unmarshal(raw, reopts); err != nil {
		return nil
	}
	return decodeMetadata(reopts.ProtoReflect(), extType)
}

// decodeMetadata pulls the attributes out of an options message that has already
// been re-decoded with a resolver that knows the extension, sorted by attribute
// name so every target renders them deterministically.
func decodeMetadata(m protoreflect.Message, extType protoreflect.ExtensionType) []metaField {
	xtd := extType.TypeDescriptor()
	if !m.Has(xtd) {
		return nil
	}

	var fields []metaField
	m.Get(xtd).Message().Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		fields = append(fields, metaField{Name: string(fd.Name()), Value: goValue(fd, v)})
		return true
	})
	sort.Slice(fields, func(i, j int) bool { return fields[i].Name < fields[j].Name })
	return fields
}

// collectEnums is collectMessages for enum values: a picker's options and a
// bitfield's flags are enum values, so this is what lets them carry display text.
func collectEnums(enums protoreflect.EnumDescriptors, extType protoreflect.ExtensionType, resolver *protoregistry.Types, out *[]entry) error {
	if extType == nil {
		return nil
	}
	for i := 0; i < enums.Len(); i++ {
		ed := enums.Get(i)
		rel := strings.TrimPrefix(string(ed.FullName()), string(ed.ParentFile().Package())+".")
		typePath := strings.Split(rel, ".")
		values := ed.Values()
		// allow_alias lets two values share a number, and the registry is keyed by
		// number: a second metadata-bearing alias would be a duplicate row (and a
		// duplicate key in the Swift dictionary literal), so it is rejected.
		claimed := map[protoreflect.EnumNumber]string{}
		for j := 0; j < values.Len(); j++ {
			ev := values.Get(j)
			mf := readEnumValueMetadata(ev, extType, resolver)
			for _, a := range mf {
				if a.Name == deprecatedAttr {
					return fmt.Errorf(
						"%s: the %q attribute is generator-managed and cannot be set in (meshtastic.enum_value_metadata); mark the value `[deprecated = true]` instead and it is mirrored automatically",
						ev.FullName(), deprecatedAttr)
				}
			}
			if enumValueIsDeprecated(ev) {
				mf = upsertBool(mf, deprecatedAttr, true)
			}
			if len(mf) == 0 {
				continue
			}
			if first, dup := claimed[ev.Number()]; dup {
				return fmt.Errorf(
					"%s: values %s and %s share number %d; metadata (or [deprecated = true]) can be attached to only one alias of a number",
					ed.FullName(), first, ev.Name(), ev.Number())
			}
			claimed[ev.Number()] = string(ev.Name())
			*out = append(*out, entry{
				Kind:        kindEnumValue,
				MessageType: string(ed.FullName()),
				TypePath:    typePath,
				FieldName:   string(ev.Name()),
				Tag:         int32(ev.Number()),
				Fields:      mf,
			})
		}
	}
	return nil
}

// checkDuplicateLabels rejects two fields of the same message, or two values of the
// same enum, carrying the same label.
//
// A label is the display name every client shows and translates from, so within one
// type it has to identify which setting is which. Duplicates are indistinguishable to
// a user and are nearly always a seeding mistake rather than intent: five
// TrafficManagementConfig fields once came out labelled "Enabled" because the tool
// lifting them from a client matched the wrong control. That failure is invisible
// otherwise - the annotation is present and syntactically valid, just wrong, and it
// ships as the source string everyone translates.
//
// Scoped per type, not globally: "Enabled" appearing once each on MQTTConfig and
// SerialConfig is fine, since the screen around it says which is which.
func checkDuplicateLabels(entries []entry) error {
	seen := map[string]map[string]string{} // type -> label -> the field that claimed it
	var problems []string
	for _, e := range entries {
		f, ok := e.fieldValue("label")
		if !ok {
			continue
		}
		label, _ := f.Value.(string)
		if label == "" {
			continue
		}
		byLabel := seen[e.MessageType]
		if byLabel == nil {
			byLabel = map[string]string{}
			seen[e.MessageType] = byLabel
		}
		if first, dup := byLabel[label]; dup {
			problems = append(problems, fmt.Sprintf(
				"%s: %s and %s both use label %q", e.MessageType, first, e.FieldName, label))
			continue
		}
		byLabel[label] = e.FieldName
	}
	if len(problems) == 0 {
		return nil
	}
	sort.Strings(problems)
	return fmt.Errorf("duplicate labels within a type:\n  %s", strings.Join(problems, "\n  "))
}

// enumValueIsDeprecated reports whether the value carries the standard
// `[deprecated = true]` option, mirrored the same way fieldIsDeprecated is.
func enumValueIsDeprecated(v protoreflect.EnumValueDescriptor) bool {
	if o, ok := v.Options().(*descriptorpb.EnumValueOptions); ok && o != nil {
		return o.GetDeprecated()
	}
	return false
}

// fieldIsDeprecated reports whether the field carries the standard
// `[deprecated = true]` option. This is a well-known FieldOptions field (not our
// custom extension), so it reads straight off the descriptor's options - no
// re-decode needed.
func fieldIsDeprecated(f protoreflect.FieldDescriptor) bool {
	if o, ok := f.Options().(*descriptorpb.FieldOptions); ok && o != nil {
		return o.GetDeprecated()
	}
	return false
}

// upsertBool sets attr to v (replacing any existing value) and keeps the
// attribute slice sorted by name, matching readMetadata's ordering so every
// target renders attributes deterministically.
func upsertBool(fields []metaField, attr string, v bool) []metaField {
	for i := range fields {
		if fields[i].Name == attr {
			fields[i].Value = v
			return fields
		}
	}
	fields = append(fields, metaField{Name: attr, Value: v})
	sort.Slice(fields, func(i, j int) bool { return fields[i].Name < fields[j].Name })
	return fields
}

func goValue(fd protoreflect.FieldDescriptor, v protoreflect.Value) any {
	switch fd.Kind() {
	case protoreflect.BoolKind:
		return v.Bool()
	case protoreflect.DoubleKind, protoreflect.FloatKind:
		return v.Float()
	case protoreflect.Int32Kind, protoreflect.Int64Kind, protoreflect.Sint32Kind,
		protoreflect.Sint64Kind, protoreflect.Sfixed32Kind, protoreflect.Sfixed64Kind:
		return v.Int()
	case protoreflect.Uint32Kind, protoreflect.Uint64Kind, protoreflect.Fixed32Kind,
		protoreflect.Fixed64Kind:
		// Exact: fieldMetadataSchema rejects the 64-bit kinds, so this is at most 2^32-1.
		return int64(v.Uint())
	default:
		return v.String()
	}
}

func parseParameter(param string) map[string]string {
	out := map[string]string{}
	for _, p := range strings.Split(param, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if k, v, ok := strings.Cut(p, "="); ok {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		} else {
			out[p] = ""
		}
	}
	return out
}
