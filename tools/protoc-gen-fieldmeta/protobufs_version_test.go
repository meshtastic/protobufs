package main

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
)

var protobufsVersionSources = map[string]string{
	"meshtastic/field_metadata.proto": fieldMetadataProtoSrc,
	"meshtastic/test.proto": `
syntax = "proto3";
package meshtastic;
import "meshtastic/field_metadata.proto";
message Outer {
  uint32 pin = 3 [(meshtastic.field_metadata) = { diy_only: true }];
}
`,
}

func generateWithProtobufsVersion(t *testing.T, target, version string) (string, error) {
	t.Helper()
	req := compileRequest(t, protobufsVersionSources, target, "meshtastic/field_metadata.proto", "meshtastic/test.proto")
	if version != "" {
		req.Parameter = proto.String("target=" + target + ",protobufs_version=" + version)
	}
	resp, err := generate(req)
	if err != nil {
		return "", err
	}
	if len(resp.GetFile()) != 1 {
		t.Fatalf("%s: want 1 generated file, got %d", target, len(resp.GetFile()))
	}
	return resp.GetFile()[0].GetContent(), nil
}

// The constant each target exposes. Firmware, the TS package, python, Rust and
// Swift clients read it by these names to fill ClientHello.protobufs_version.
var protobufsVersionDecl = map[string]string{
	"c":          `#define meshtastic_PROTOBUFS_VERSION "%s"`,
	"python":     `PROTOBUFS_VERSION: str = "%s"`,
	"typescript": `export const PROTOBUFS_VERSION = "%s";`,
	"rust":       `pub const PROTOBUFS_VERSION: &str = "%s";`,
	"swift":      `    public static let protobufsVersion = "%s"`,
}

// Catches a target that drops or renames the constant, or emits it only when a
// version is passed, which breaks consumers that reference it unconditionally.
func TestEveryTargetEmitsTheProtobufsVersionConstant(t *testing.T) {
	for target := range emitters {
		for _, version := range []string{"", "2.8.3+60.gc850826"} {
			out, err := generateWithProtobufsVersion(t, target, version)
			if err != nil {
				t.Fatalf("%s %q: %v", target, version, err)
			}
			want := strings.Replace(protobufsVersionDecl[target], "%s", version, 1)
			if !strings.Contains(out, want+"\n") {
				t.Errorf("%s with protobufs_version %q: missing line %q", target, version, want)
			}
		}
	}
}

// Catches a validator that lets a Maven snapshot name, a raw git describe or an
// over-long value through to the 32-byte ClientHello field (design#195 req 6).
func TestProtobufsVersionAcceptsOnlyTheSpecForms(t *testing.T) {
	accepted := []string{
		"2.8.3",
		"2.8.3+60.gc850826",
		"2.8.3+60.gc850826.dirty",
		"2.8.3+0.g1994e14.dirty",
	}
	rejected := []string{
		"2.8.3.60-gc850826-SNAPSHOT",
		"2.8.3-b-feat-client-hello.61-g1994e14-SNAPSHOT",
		"2.8.3-60-gc850826",
		"v2.8.3",
		"2.8",
		"2.8.3+60.c850826",
		"2.8.3+60.gC850826",
		"2.8.3+60.gc850826-dirty",
		"10000.10000.10000+1000.gc8508261234.dirty",
	}
	for _, v := range accepted {
		if _, err := generateWithProtobufsVersion(t, "c", v); err != nil {
			t.Errorf("rejected valid protobufs_version %q: %v", v, err)
		}
	}
	for _, v := range rejected {
		if _, err := generateWithProtobufsVersion(t, "c", v); err == nil {
			t.Errorf("accepted invalid protobufs_version %q", v)
		}
	}
}
