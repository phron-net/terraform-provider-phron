package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

// Scheduled disk backups are turned on and off in place, and a Server that
// changes size and uplink in the same update still gets its enrolment.
func TestServerScheduledDiskBackupsOnUpdate(t *testing.T) {
	ctx := context.Background()
	fake := newFakeServerService()
	r := &serverResource{clients: newTestClients(t, fake, nil)}
	m := testServerModel()
	if err := r.doCreate(ctx, m, &diag.Diagnostics{}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if fake.enrols != 0 || fake.servers["srv-1"].GetScheduledDiskBackupsEnrolled() {
		t.Fatal("a new Server was enrolled in scheduled disk backups")
	}

	on := *m
	on.ScheduledDiskBackups = types.BoolValue(true)
	if err := r.doUpdate(ctx, &on, m, &diag.Diagnostics{}); err != nil {
		t.Fatalf("enrol: %v", err)
	}
	if fake.enrols != 1 || !fake.servers["srv-1"].GetScheduledDiskBackupsEnrolled() || !on.ScheduledDiskBackups.ValueBool() {
		t.Fatalf("enrol on update: enrols %d, enrolled %v, plan %v", fake.enrols, fake.servers["srv-1"].GetScheduledDiskBackupsEnrolled(), on.ScheduledDiskBackups.ValueBool())
	}
	if len(fake.resizes) != 0 {
		t.Fatalf("enrolling resized the Server: resizes %d", len(fake.resizes))
	}

	off := on
	off.ScheduledDiskBackups = types.BoolValue(false)
	if err := r.doUpdate(ctx, &off, &on, &diag.Diagnostics{}); err != nil {
		t.Fatalf("unenrol: %v", err)
	}
	if fake.unenrols != 1 || fake.servers["srv-1"].GetScheduledDiskBackupsEnrolled() || off.ScheduledDiskBackups.ValueBool() {
		t.Fatalf("unenrol on update: unenrols %d, enrolled %v, plan %v", fake.unenrols, fake.servers["srv-1"].GetScheduledDiskBackupsEnrolled(), off.ScheduledDiskBackups.ValueBool())
	}

	// The resize is applied first and copies the API's answer (not enrolled) into the plan; the enrolment
	// the configuration asks for must still be sent.
	both := off
	both.VCPUs = types.Int64Value(4)
	both.Uplink = types.StringValue("10gbps")
	both.ScheduledDiskBackups = types.BoolValue(true)
	if err := r.doUpdate(ctx, &both, &off, &diag.Diagnostics{}); err != nil {
		t.Fatalf("resize, uplink and enrol: %v", err)
	}
	got := fake.servers["srv-1"]
	// The size and the uplink go in one ResizeServer.
	if len(fake.resizes) != 1 || fake.resizes[0].GetUplink() != phronv1.ServerUplink_SERVER_UPLINK_10_GBPS_SHARED || fake.enrols != 2 {
		t.Fatalf("combined update: resizes %d, enrols %d", len(fake.resizes), fake.enrols)
	}
	if !got.GetScheduledDiskBackupsEnrolled() || got.GetUplink() != phronv1.ServerUplink_SERVER_UPLINK_10_GBPS_SHARED || got.GetSize().GetVcpus() != 4 || !both.ScheduledDiskBackups.ValueBool() {
		t.Fatalf("combined update left the Server %+v with plan %v", got, both.ScheduledDiskBackups.ValueBool())
	}
}
