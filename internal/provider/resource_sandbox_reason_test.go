package provider

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Every state reason of the API contract has a word the provider reports, and the description of
// state_reason names it. A reason the contract gains fails here until it is described.
func TestSandboxStateReasonsAreAllNamed(t *testing.T) {
	resp := &resource.SchemaResponse{}
	NewSandboxResource().Schema(context.Background(), resource.SchemaRequest{}, resp)
	description := resp.Schema.Attributes["state_reason"].GetDescription()

	for number, name := range phronv1.SandboxStateReason_name {
		if phronv1.SandboxStateReason(number) == phronv1.SandboxStateReason_SANDBOX_STATE_REASON_UNSPECIFIED {
			continue
		}
		word := enumWord("SANDBOX_STATE_REASON_", name)
		if !strings.Contains(description, "`"+word+"`") {
			t.Errorf("state_reason's description does not name %q (value %d)", word, number)
		}
	}
	// The API answers JSON with enum names, and the client drops a name its contract does not hold.
	var sandbox phronv1.Sandbox
	answer := []byte(`{"stateReason":"SANDBOX_STATE_REASON_RESUME_FAILED"}`)
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(answer, &sandbox); err != nil {
		t.Fatal(err)
	}
	if got := enumWord("SANDBOX_STATE_REASON_", sandbox.GetStateReason().String()); got != "resume_failed" {
		t.Errorf("a resume that could not run reads as %q, want resume_failed", got)
	}
}

// The File System that kept a resume from running is reported, and is null when there is none.
func TestSandboxResumeRefusedByFileSystem(t *testing.T) {
	m := sandboxModel{FileSystems: types.SetNull(fileSystemType)}
	id := "fs-1"
	applySandbox(&m, &phronv1.Sandbox{ResumeRefusedByFileSystemId: &id})
	if m.ResumeRefusedBy.ValueString() != id {
		t.Fatalf("got %s", m.ResumeRefusedBy)
	}
	applySandbox(&m, &phronv1.Sandbox{})
	if !m.ResumeRefusedBy.IsNull() {
		t.Fatalf("got %s, want null", m.ResumeRefusedBy)
	}
}

// An unexpected stop is reported with the age of the files when they are older than it, and both are null without one.
func TestSandboxUnexpectedStop(t *testing.T) {
	m := sandboxModel{FileSystems: types.SetNull(fileSystemType)}
	at := timestamppb.New(time.Date(2026, 12, 29, 11, 33, 11, 0, time.UTC))
	older := timestamppb.New(time.Date(2026, 12, 29, 11, 17, 18, 0, time.UTC))
	applySandbox(&m, &phronv1.Sandbox{StoppedUnexpectedlyAt: at, FilesAsOf: older})
	if m.StoppedUnexpectedlyAt.ValueString() != "2026-12-29T11:33:11Z" || m.FilesAsOf.ValueString() != "2026-12-29T11:17:18Z" {
		t.Fatalf("got %s, %s", m.StoppedUnexpectedlyAt, m.FilesAsOf)
	}
	applySandbox(&m, &phronv1.Sandbox{StoppedUnexpectedlyAt: at, FilesMayBeMissing: true})
	if !m.FilesMayBeMissing.ValueBool() || !m.FilesAsOf.IsNull() {
		t.Fatalf("got %s, %s", m.FilesMayBeMissing, m.FilesAsOf)
	}
	applySandbox(&m, &phronv1.Sandbox{StoppedUnexpectedlyAt: at})
	if m.FilesMayBeMissing.ValueBool() || !m.FilesAsOf.IsNull() {
		t.Fatalf("files kept read as %s, want null", m.FilesAsOf)
	}
	applySandbox(&m, &phronv1.Sandbox{})
	if !m.StoppedUnexpectedlyAt.IsNull() {
		t.Fatalf("got %s, want null", m.StoppedUnexpectedlyAt)
	}
}
