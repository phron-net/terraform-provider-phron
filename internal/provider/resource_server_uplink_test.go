package provider

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

func TestUplinkMapping(t *testing.T) {
	if _, err := uplinkToProto("2gbps"); err == nil {
		t.Fatal("want error for an uplink that is not sold")
	}
	if got, _ := uplinkToProto("10gbps"); got != phronv1.ServerUplink_SERVER_UPLINK_10_GBPS_SHARED {
		t.Fatalf("10gbps: got %v", got)
	}
	if got, _ := uplinkToProto(""); got != phronv1.ServerUplink_SERVER_UPLINK_1_GBPS_SHARED {
		t.Fatalf("unset: got %v, want 1 Gbps", got)
	}
	if got := uplinkFromProto(phronv1.ServerUplink_SERVER_UPLINK_UNSPECIFIED); got != "1gbps" {
		t.Fatalf("UNSPECIFIED reads as %q, want 1gbps", got)
	}
}

// An uplink change is a ResizeServer that carries the tier and the Server's own size; nothing else changes.
func TestServerUplinkChangeIsAResize(t *testing.T) {
	ctx := context.Background()
	fake := newFakeServerService()
	r := &serverResource{clients: newTestClients(t, fake, nil)}
	m := testServerModel()
	if err := r.doCreate(ctx, m, &diag.Diagnostics{}); err != nil {
		t.Fatalf("create: %v", err)
	}

	plan := *m
	plan.Uplink = types.StringValue("10gbps")
	diags := diag.Diagnostics{}
	if err := r.doUpdate(ctx, &plan, m, &diags); err != nil {
		t.Fatalf("uplink to 10gbps: %v", err)
	}
	if diags.WarningsCount() != 0 {
		t.Fatalf("a 10 Gbps Server with room warns: %v", diags)
	}
	if len(fake.resizes) != 1 || fake.resizes[0].GetUplink() != phronv1.ServerUplink_SERVER_UPLINK_10_GBPS_SHARED {
		t.Fatalf("uplink change not sent as one ResizeServer to 10 Gbps: %+v", fake.resizes)
	}
	if got := fake.resizes[0].GetSize(); int64(got.GetVcpus()) != m.VCPUs.ValueInt64() || int64(got.GetMemoryGib()) != m.MemoryGiB.ValueInt64() || int64(got.GetDiskGib()) != m.DiskGiB.ValueInt64() {
		t.Fatalf("uplink change sent size %+v, want the Server's own %v vCPUs, %v GiB memory, %v GiB disk", got, m.VCPUs, m.MemoryGiB, m.DiskGiB)
	}
	if got := fake.servers["srv-1"].GetUplink(); got != phronv1.ServerUplink_SERVER_UPLINK_10_GBPS_SHARED || plan.Uplink.ValueString() != "10gbps" {
		t.Fatalf("server uplink %v, plan uplink %q", got, plan.Uplink.ValueString())
	}

	// Back to 1 Gbps is another resize.
	back := plan
	back.Uplink = types.StringValue("1gbps")
	if err := r.doUpdate(ctx, &back, &plan, &diag.Diagnostics{}); err != nil {
		t.Fatalf("uplink to 1gbps: %v", err)
	}
	if len(fake.resizes) != 2 || fake.resizes[1].GetUplink() != phronv1.ServerUplink_SERVER_UPLINK_1_GBPS_SHARED || fake.servers["srv-1"].GetUplink() != phronv1.ServerUplink_SERVER_UPLINK_1_GBPS_SHARED {
		t.Fatalf("second uplink change: %+v", fake.resizes)
	}
}

// With no 10 Gbit room the resize succeeds on 1 Gbps: the rest of it is applied, the state keeps the 10gbps the
// configuration asks for, and a warning says the link is set up later.
func TestServerUplinkWithoutRoomIsAppliedOn1GbpsWithAWarning(t *testing.T) {
	ctx := context.Background()
	fake := newFakeServerService()
	fake.uplinkNoRoom = true
	r := &serverResource{clients: newTestClients(t, fake, nil)}
	m := testServerModel()
	if err := r.doCreate(ctx, m, &diag.Diagnostics{}); err != nil {
		t.Fatalf("create: %v", err)
	}

	plan := *m
	plan.Uplink = types.StringValue("10gbps")
	plan.VCPUs = types.Int64Value(m.VCPUs.ValueInt64() + 2)
	diags := diag.Diagnostics{}
	if err := r.doUpdate(ctx, &plan, m, &diags); err != nil {
		t.Fatalf("uplink to 10gbps without room: want no error, got %v", err)
	}
	if diags.HasError() || diags.WarningsCount() != 1 {
		t.Fatalf("diagnostics %v, want one warning and no error", diags)
	}
	if s := fake.servers["srv-1"]; s.GetUplink() != phronv1.ServerUplink_SERVER_UPLINK_1_GBPS_SHARED || s.GetSize().GetVcpus() != int32(plan.VCPUs.ValueInt64()) {
		t.Fatalf("server uplink %v, vcpus %d; want 1 Gbps and the resized %d vCPUs", s.GetUplink(), s.GetSize().GetVcpus(), plan.VCPUs.ValueInt64())
	}
	if plan.Uplink.ValueString() != "10gbps" {
		t.Fatalf("state uplink %q, want the configured 10gbps", plan.Uplink.ValueString())
	}

	// A refresh reads the tier the Server holds, so the next plan shows the change again.
	read := plan
	applyServer(ctx, &read, fake.servers["srv-1"], true)
	if read.Uplink.ValueString() != "1gbps" {
		t.Fatalf("refresh reads uplink %q, want 1gbps", read.Uplink.ValueString())
	}
}

// RESOURCE_EXHAUSTED from ResizeServer (the room went between the check and the resize) is still an error.
func TestServerUplinkResizeExhaustedStaysAnError(t *testing.T) {
	ctx := context.Background()
	fake := newFakeServerService()
	r := &serverResource{clients: newTestClients(t, fake, nil)}
	m := testServerModel()
	if err := r.doCreate(ctx, m, &diag.Diagnostics{}); err != nil {
		t.Fatalf("create: %v", err)
	}
	fake.resizeExhausted = true

	plan := *m
	plan.Uplink = types.StringValue("10gbps")
	err := r.doUpdate(ctx, &plan, m, &diag.Diagnostics{})
	if connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Fatalf("want RESOURCE_EXHAUSTED as an error, got %v", err)
	}
	if got := fake.servers["srv-1"].GetUplink(); got != phronv1.ServerUplink_SERVER_UPLINK_1_GBPS_SHARED {
		t.Fatalf("refused resize changed the uplink to %v", got)
	}
}

// A create with 10gbps and no 10 Gbit room is created on 1 Gbps; the state keeps the configured 10gbps and warns.
func TestServerCreateWithoutRoomWarnsAndKeepsTheConfiguredUplink(t *testing.T) {
	ctx := context.Background()
	fake := newFakeServerService()
	fake.uplinkNoRoom = true
	r := &serverResource{clients: newTestClients(t, fake, nil)}
	m := testServerModel()
	m.Uplink = types.StringValue("10gbps")
	diags := diag.Diagnostics{}
	if err := r.doCreate(ctx, m, &diags); err != nil {
		t.Fatalf("create without room: want no error, got %v", err)
	}
	if got := fake.servers["srv-1"].GetUplink(); got != phronv1.ServerUplink_SERVER_UPLINK_1_GBPS_SHARED {
		t.Fatalf("created on %v, want 1 Gbps", got)
	}
	if m.Uplink.ValueString() != "10gbps" || diags.WarningsCount() != 1 || diags.HasError() {
		t.Fatalf("model uplink %q, diagnostics %v; want 10gbps and one warning", m.Uplink.ValueString(), diags)
	}
}

// The state reads the tier the Server holds, whatever the configuration said before.
func TestApplyServerReadsTheTierTheServerHolds(t *testing.T) {
	ctx := context.Background()
	m := testServerModel()
	m.Uplink = types.StringValue("10gbps")
	applyServer(ctx, m, &phronv1.Server{Uplink: phronv1.ServerUplink_SERVER_UPLINK_1_GBPS_SHARED}, true)
	if m.Uplink.ValueString() != "1gbps" {
		t.Fatalf("1 Gbps Server reads uplink %q, want 1gbps", m.Uplink.ValueString())
	}
	applyServer(ctx, m, &phronv1.Server{Uplink: phronv1.ServerUplink_SERVER_UPLINK_10_GBPS_SHARED}, true)
	if m.Uplink.ValueString() != "10gbps" {
		t.Fatalf("10 Gbps Server reads uplink %q, want 10gbps", m.Uplink.ValueString())
	}
}
