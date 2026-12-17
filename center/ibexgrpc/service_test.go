package ibexgrpc

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/ccfos/nightingale/v6/models"
)

func TestBuildSnapshotStableAndFullSync(t *testing.T) {
	records := []models.CategrafRemoteConfig{
		{Plugin: "redis", Format: "toml", Content: "addr = \"127.0.0.1:6379\"\n"},
		{Plugin: "cpu", Format: "toml", Content: "percpu = true\n"},
	}
	first := buildSnapshot(records)
	second := buildSnapshot([]models.CategrafRemoteConfig{records[1], records[0]})
	if first.ConfigVersion == "" {
		t.Fatal("snapshot version must not be empty")
	}
	if first.ConfigVersion != second.ConfigVersion {
		t.Fatalf("version depends on record order: %s != %s", first.ConfigVersion, second.ConfigVersion)
	}
	if !first.FullSync {
		t.Fatal("gRPC config snapshots must be full snapshots")
	}
	if len(first.Configs) != 2 {
		t.Fatalf("got %d configs, want 2", len(first.Configs))
	}
	if first.Configs[0].Plugin != "cpu" || first.Configs[1].Plugin != "redis" {
		t.Fatalf("configs are not sorted by plugin: %#v", first.Configs)
	}

	want := sha256.Sum256([]byte("toml\x00" + records[0].Content))
	if got := first.Configs[1].Checksum; got != hex.EncodeToString(want[:]) {
		t.Fatalf("redis checksum=%s, want %s", got, hex.EncodeToString(want[:]))
	}
}

func TestBuildEmptySnapshotStillHasVersion(t *testing.T) {
	got := buildSnapshot(nil)
	if got.ConfigVersion == "" {
		t.Fatal("empty full snapshot must have a stable version")
	}
	if !got.FullSync {
		t.Fatal("empty config set must still be a full snapshot")
	}
	if len(got.Configs) != 0 {
		t.Fatalf("empty snapshot contains configs: %#v", got.Configs)
	}
}

func TestJSONCodecRoundTrip(t *testing.T) {
	input := AgentRequest{
		Type: "heartbeat", Ident: "host-a", ConfigVersion: "version-1",
		ReportTasks: []ReportTask{{Id: 11, Clock: 12, Status: "finished", Stdout: "ok"}},
	}
	encoded, err := (jsonCodec{}).Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	var output AgentRequest
	if err := (jsonCodec{}).Unmarshal(encoded, &output); err != nil {
		t.Fatal(err)
	}
	if output.Type != input.Type || output.Ident != input.Ident || output.ConfigVersion != input.ConfigVersion {
		t.Fatalf("wire round trip mismatch: %#v", output)
	}
	if len(output.ReportTasks) != 1 || output.ReportTasks[0].Id != 11 {
		t.Fatalf("wire report tasks mismatch: %#v", output.ReportTasks)
	}
}

func TestBuildSnapshotIncludesExplicitDisabledPlugin(t *testing.T) {
	records := []models.CategrafRemoteConfig{
		{Plugin: "postgresql", Format: "toml", Content: "address = \"127.0.0.1:5432\"\n", Disabled: true},
	}
	got := buildSnapshot(records)
	if len(got.Configs) != 0 {
		t.Fatalf("disabled plugin should not include active configs: %#v", got.Configs)
	}
	if len(got.DisabledPlugins) != 1 || got.DisabledPlugins[0] != "postgresql" {
		t.Fatalf("disabled plugins=%v, want [postgresql]", got.DisabledPlugins)
	}
	withoutDisabled := buildSnapshot(nil)
	if got.ConfigVersion == withoutDisabled.ConfigVersion {
		t.Fatal("disabled plugin tombstone must change the snapshot version")
	}
}
