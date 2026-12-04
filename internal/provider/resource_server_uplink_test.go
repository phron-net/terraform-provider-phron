package provider

import (
	"context"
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

// An uplink change happens in place: it is sent with a request id and does not resize the Server.
func TestServerUplinkChangeInPlace(t *testing.T) {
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
	if len(fake.uplinkChanges) != 1 || fake.uplinkChanges[0].GetUplink() != phronv1.ServerUplink_SERVER_UPLINK_10_GBPS_SHARED || fake.uplinkChanges[0].GetRequestId() == "" {
		t.Fatalf("uplink change not sent as 10 Gbps with a request id: %+v", fake.uplinkChanges)
	}
	if got := fake.servers["srv-1"].GetUplink(); got != phronv1.ServerUplink_SERVER_UPLINK_10_GBPS_SHARED || plan.Uplink.ValueString() != "10gbps" {
		t.Fatalf("server uplink %v, plan uplink %q", got, plan.Uplink.ValueString())
	}
	if len(fake.resizes) != 0 {
		t.Fatalf("an uplink change resized the Server: %+v", fake.resizes)
	}

	// Back to 1 Gbps is another change, with its own request id.
	back := plan
	back.Uplink = types.StringValue("1gbps")
	if err := r.doUpdate(ctx, &back, &plan); err != nil {
		t.Fatalf("uplink to 1gbps: %v", err)
	}
	if len(fake.uplinkChanges) != 2 || fake.servers["srv-1"].GetUplink() != phronv1.ServerUplink_SERVER_UPLINK_1_GBPS_SHARED || fake.uplinkChanges[0].GetRequestId() == fake.uplinkChanges[1].GetRequestId() {
		t.Fatalf("second uplink change: %+v", fake.uplinkChanges)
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
	applyServer(ctx, m, s, false)
	if m.Uplink.ValueString() != "10gbps" || !m.UplinkPending.ValueBool() {
		t.Fatalf("pending upgrade: uplink %q pending %v, want 10gbps and true", m.Uplink.ValueString(), m.UplinkPending.ValueBool())
	}

	s = &phronv1.Server{Uplink: phronv1.ServerUplink_SERVER_UPLINK_10_GBPS_SHARED}
	applyServer(ctx, m, s, false)
	if m.Uplink.ValueString() != "10gbps" || m.UplinkPending.ValueBool() {
		t.Fatalf("applied upgrade: uplink %q pending %v, want 10gbps and false", m.Uplink.ValueString(), m.UplinkPending.ValueBool())
	}
}
