package provider

import (
	"context"
	"errors"
	"testing"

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
	if err := r.doCreate(ctx, m); err != nil {
		t.Fatalf("create: %v", err)
	}

	plan := *m
	plan.Uplink = types.StringValue("10gbps")
	if err := r.doUpdate(ctx, &plan, m); err != nil {
		t.Fatalf("uplink to 10gbps: %v", err)
	}
	if len(fake.resizes) != 1 || fake.resizes[0].GetUplink() != phronv1.ServerUplink_SERVER_UPLINK_10_GBPS_SHARED {
		t.Fatalf("uplink change not sent as one ResizeServer to 10 Gbps: %+v", fake.resizes)
	}
	if got := fake.resizes[0].GetSize(); int64(got.GetVcpus()) != m.VCPUs.ValueInt64() || int64(got.GetMemoryGib()) != m.MemoryGiB.ValueInt64() || int64(got.GetDiskGib()) != m.DiskGiB.ValueInt64() {
		t.Fatalf("uplink change sent size %+v, want the Server's own %v vCPUs, %v GiB memory, %v GiB disk", got, m.VCPUs, m.MemoryGiB, m.DiskGiB)
	}
	if got := fake.servers["srv-1"].GetUplink(); got != phronv1.ServerUplink_SERVER_UPLINK_10_GBPS_SHARED || plan.Uplink.ValueString() != "10gbps" || plan.UplinkPending.ValueBool() {
		t.Fatalf("server uplink %v, plan uplink %q pending %v", got, plan.Uplink.ValueString(), plan.UplinkPending.ValueBool())
	}

	// Back to 1 Gbps is another resize.
	back := plan
	back.Uplink = types.StringValue("1gbps")
	if err := r.doUpdate(ctx, &back, &plan); err != nil {
		t.Fatalf("uplink to 1gbps: %v", err)
	}
	if len(fake.resizes) != 2 || fake.resizes[1].GetUplink() != phronv1.ServerUplink_SERVER_UPLINK_1_GBPS_SHARED || fake.servers["srv-1"].GetUplink() != phronv1.ServerUplink_SERVER_UPLINK_1_GBPS_SHARED {
		t.Fatalf("second uplink change: %+v", fake.resizes)
	}
}

// A 10gbps uplink with no 10 Gbit room is refused as a whole and recorded as a wish: the update fails with
// uplinkNoRoomError, the Server stays on 1 Gbps, and the plan holds the Server as the API reports it (uplink reads
// 10gbps, uplink_pending is true).
func TestServerUplinkWithoutRoomIsRefusedAndRecorded(t *testing.T) {
	ctx := context.Background()
	fake := newFakeServerService()
	fake.uplinkNoRoom = true
	r := &serverResource{clients: newTestClients(t, fake, nil)}
	m := testServerModel()
	if err := r.doCreate(ctx, m); err != nil {
		t.Fatalf("create: %v", err)
	}

	plan := *m
	plan.Uplink = types.StringValue("10gbps")
	var noRoom *uplinkNoRoomError
	if err := r.doUpdate(ctx, &plan, m); !errors.As(err, &noRoom) {
		t.Fatalf("uplink to 10gbps without room: want uplinkNoRoomError, got %v", err)
	}
	if s := fake.servers["srv-1"]; s.GetUplink() != phronv1.ServerUplink_SERVER_UPLINK_1_GBPS_SHARED || s.GetUplinkRequested() != phronv1.ServerUplink_SERVER_UPLINK_10_GBPS_SHARED {
		t.Fatalf("server uplink %v, recorded wish %v; want 1 Gbps with the 10 Gbps wish", s.GetUplink(), s.GetUplinkRequested())
	}
	if plan.Uplink.ValueString() != "10gbps" || !plan.UplinkPending.ValueBool() {
		t.Fatalf("plan after the refusal: uplink %q pending %v, want 10gbps and true", plan.Uplink.ValueString(), plan.UplinkPending.ValueBool())
	}
}

// A recorded 10 Gbps upgrade that is not installed yet reads as the tier asked for, with uplink_pending set, so a
// plan with uplink = "10gbps" stays stable while the API still reports 1 Gbps.
func TestApplyServerReadsAPendingUplinkAsTheRequestedTier(t *testing.T) {
	ctx := context.Background()
	m := testServerModel()
	s := &phronv1.Server{
		Uplink:          phronv1.ServerUplink_SERVER_UPLINK_1_GBPS_SHARED,
		UplinkRequested: phronv1.ServerUplink_SERVER_UPLINK_10_GBPS_SHARED,
	}
	applyServer(ctx, m, s, true)
	if m.Uplink.ValueString() != "10gbps" || !m.UplinkPending.ValueBool() {
		t.Fatalf("pending upgrade: uplink %q pending %v, want 10gbps and true", m.Uplink.ValueString(), m.UplinkPending.ValueBool())
	}

	s = &phronv1.Server{Uplink: phronv1.ServerUplink_SERVER_UPLINK_10_GBPS_SHARED}
	applyServer(ctx, m, s, true)
	if m.Uplink.ValueString() != "10gbps" || m.UplinkPending.ValueBool() {
		t.Fatalf("applied upgrade: uplink %q pending %v, want 10gbps and false", m.Uplink.ValueString(), m.UplinkPending.ValueBool())
	}
}
