package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

// The commitment term the API reports is the Server's commitment, so an imported Lite Server plans with its term. A term the
// API does not report (no commitment at create, or a create order that predates the report) keeps the model's value, so an
// apply that reads no term shows no change.
func TestApplyServerCommitmentTerm(t *testing.T) {
	term := func(months int32) *int32 { return &months }
	for _, c := range []struct {
		name     string
		reported *int32
		before   types.Int64
		want     types.Int64
	}{
		{"an import takes the reported term", term(18), types.Int64Null(), types.Int64Value(18)},
		{"a configured term is confirmed", term(24), types.Int64Value(24), types.Int64Value(24)},
		{"an unreported term keeps the configured value", nil, types.Int64Value(18), types.Int64Value(18)},
		{"an unreported term with none configured stays none", nil, types.Int64Null(), types.Int64Null()},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := &serverModel{Commitment: c.before}
			applyServer(context.Background(), m, &phronv1.Server{CommitmentTermMonths: c.reported}, false)
			if !m.Commitment.Equal(c.want) {
				t.Fatalf("commitment = %v, want %v", m.Commitment, c.want)
			}
		})
	}
}
