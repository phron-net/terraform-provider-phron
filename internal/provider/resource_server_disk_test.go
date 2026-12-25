package provider

import (
	"testing"
	"time"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestApplyServerDisk(t *testing.T) {
	m := &serverModel{}
	applyServerDisk(m, &phronv1.Server{})
	if !m.DiskMissing.IsNull() || m.FailedRestoreReason.ValueString() != "" || m.FailedRestoreBackupID.ValueString() != "" {
		t.Fatalf("an answer that did not look: %v %v", m.DiskMissing, m.FailedRestoreReason)
	}
	missing := true
	applyServerDisk(m, &phronv1.Server{
		DiskMissing:     &missing,
		ResizeGivenUpAt: timestamppb.New(time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)),
		FailedRestore: &phronv1.ServerFailedRestore{
			EndedAt:      timestamppb.New(time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)),
			Reason:       phronv1.ServerFailedRestoreReason_SERVER_FAILED_RESTORE_REASON_DAMAGED_COPY,
			DiskBackupId: "copy-1",
		},
	})
	if !m.DiskMissing.ValueBool() || m.FailedRestoreReason.ValueString() != "damaged_copy" ||
		m.FailedRestoreEndedAt.ValueString() != "2026-12-24T10:00:00Z" || m.FailedRestoreBackupID.ValueString() != "copy-1" {
		t.Fatalf("got %v %v %v %v", m.DiskMissing, m.FailedRestoreReason, m.FailedRestoreEndedAt, m.FailedRestoreBackupID)
	}
	if m.ResizeGivenUpAt.ValueString() != "2026-12-25T09:00:00Z" {
		t.Fatalf("resize given up: %v", m.ResizeGivenUpAt)
	}
}
