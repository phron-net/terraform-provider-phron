package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

// planServerChange decides every call of an in-place change from the plan and the prior state alone.
func TestPlanServerChange(t *testing.T) {
	prior := func() *serverModel {
		m := testServerModel()
		m.ID = types.StringValue("srv-1")
		m.SeriesCode = types.StringValue("I-SPR")
		m.InstallMediaIDs = types.ListNull(types.StringType)
		return m
	}
	media := func(ids ...string) types.List {
		v := make([]attr.Value, 0, len(ids))
		for _, id := range ids {
			v = append(v, types.StringValue(id))
		}
		return types.ListValueMust(types.StringType, v)
	}
	for _, c := range []struct {
		name   string
		change func(plan, prior *serverModel)
		check  func(t *testing.T, c serverChange)
	}{
		{"nothing", func(_, _ *serverModel) {}, func(t *testing.T, c serverChange) {
			if c.resize != nil || c.series != "" || c.backups != nil || len(c.attachments)+len(c.attachMedia)+len(c.detachMedia) != 0 {
				t.Fatalf("calls for no change: %+v", c)
			}
		}},
		{"size: a resize that keeps the uplink and sends no own_prefix", func(p, _ *serverModel) { p.VCPUs = types.Int64Value(4) }, func(t *testing.T, c serverChange) {
			if c.resize == nil || c.resize.GetSize().GetVcpus() != 4 || c.resize.Uplink != phronv1.ServerUplink_SERVER_UPLINK_UNSPECIFIED || c.resize.OwnPrefix != nil {
				t.Fatalf("resize %+v", c.resize)
			}
		}},
		{"own_prefix kept true: sent with every resize", func(p, pr *serverModel) {
			p.OwnPrefix, pr.OwnPrefix = types.BoolValue(true), types.BoolValue(true)
			p.VCPUs = types.Int64Value(8)
		}, func(t *testing.T, c serverChange) {
			if c.resize == nil || c.resize.OwnPrefix == nil || !*c.resize.OwnPrefix || c.prefixChanged {
				t.Fatalf("resize %+v", c.resize)
			}
		}},
		{"own_prefix bought with fresh_own_prefix: the resize carries both", func(p, _ *serverModel) {
			p.OwnPrefix, p.FreshOwnPrefix = types.BoolValue(true), types.BoolValue(true)
		}, func(t *testing.T, c serverChange) {
			if c.resize == nil || c.resize.OwnPrefix == nil || !*c.resize.OwnPrefix || !c.resize.GetFreshOwnPrefix() || !c.prefixChanged {
				t.Fatalf("resize %+v", c.resize)
			}
		}},
		{"own_prefix bought without fresh_own_prefix: a plain purchase", func(p, _ *serverModel) {
			p.OwnPrefix, p.FreshOwnPrefix = types.BoolValue(true), types.BoolValue(false)
		}, func(t *testing.T, c serverChange) {
			if c.resize == nil || c.resize.OwnPrefix == nil || !*c.resize.OwnPrefix || c.resize.GetFreshOwnPrefix() {
				t.Fatalf("resize %+v", c.resize)
			}
		}},
		{"fresh_own_prefix alone: nothing is bought, no call", func(p, _ *serverModel) {
			p.FreshOwnPrefix = types.BoolValue(true)
		}, func(t *testing.T, c serverChange) {
			if c.resize != nil || c.series != "" || c.backups != nil {
				t.Fatalf("calls for the flag alone: %+v", c)
			}
		}},
		{"own_prefix kept true with fresh_own_prefix: a resize does not repeat the purchase", func(p, pr *serverModel) {
			p.OwnPrefix, pr.OwnPrefix = types.BoolValue(true), types.BoolValue(true)
			p.FreshOwnPrefix, pr.FreshOwnPrefix = types.BoolValue(true), types.BoolValue(true)
			p.VCPUs = types.Int64Value(8)
		}, func(t *testing.T, c serverChange) {
			if c.resize == nil || c.resize.OwnPrefix == nil || !*c.resize.OwnPrefix || c.resize.GetFreshOwnPrefix() {
				t.Fatalf("resize %+v", c.resize)
			}
		}},
		{"own_prefix given up with fresh_own_prefix: no purchase, not sent", func(p, pr *serverModel) {
			p.OwnPrefix, pr.OwnPrefix = types.BoolValue(false), types.BoolValue(true)
			p.FreshOwnPrefix = types.BoolValue(true)
		}, func(t *testing.T, c serverChange) {
			if c.resize == nil || c.resize.OwnPrefix == nil || *c.resize.OwnPrefix || c.resize.GetFreshOwnPrefix() {
				t.Fatalf("resize %+v", c.resize)
			}
		}},
		{"series with a size: the series change carries it, no resize", func(p, _ *serverModel) {
			p.SeriesCode = types.StringValue("A-RPH")
			p.VCPUs = types.Int64Value(4)
		}, func(t *testing.T, c serverChange) {
			if c.series != "A-RPH" || c.resize != nil || c.size.GetVcpus() != 4 {
				t.Fatalf("series %q, resize %+v, size %+v", c.series, c.resize, c.size)
			}
		}},
		{"series with an uplink: a resize follows for the uplink", func(p, _ *serverModel) {
			p.SeriesCode = types.StringValue("A-RPH")
			p.Uplink = types.StringValue("10gbps")
		}, func(t *testing.T, c serverChange) {
			if c.series != "A-RPH" || c.resize == nil || c.resize.Uplink != phronv1.ServerUplink_SERVER_UPLINK_10_GBPS_SHARED {
				t.Fatalf("series %q, resize %+v", c.series, c.resize)
			}
		}},
		{"backups and installer images", func(p, pr *serverModel) {
			p.ScheduledDiskBackups = types.BoolValue(true)
			p.InstallMediaIDs, pr.InstallMediaIDs = media("b", "c"), media("a", "b")
		}, func(t *testing.T, c serverChange) {
			if c.backups == nil || !*c.backups || len(c.detachMedia) != 1 || c.detachMedia[0] != "a" || len(c.attachMedia) != 1 || c.attachMedia[0] != "c" {
				t.Fatalf("backups %v, detach %v, attach %v", c.backups, c.detachMedia, c.attachMedia)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			plan, pr := prior(), prior()
			c.change(plan, pr)
			got, err := planServerChange(context.Background(), plan, pr)
			if err != nil {
				t.Fatal(err)
			}
			c.check(t, got)
		})
	}
}

// A create plans only what is set after the Server runs: the attachments and the backups. Its installer images, size
// and uplink go with the create itself.
func TestPlanServerChangeOnCreate(t *testing.T) {
	m := testServerModel()
	m.ScheduledDiskBackups = types.BoolValue(true)
	m.InstallMediaIDs = types.ListValueMust(types.StringType, []attr.Value{types.StringValue("iso-1")})
	m.PrivateNetworkAllowed = allowedAddressesValue(map[string][]string{"pn-1": {"10.0.0.5"}})
	got, err := planServerChange(context.Background(), m, &serverModel{})
	if err != nil {
		t.Fatal(err)
	}
	if got.backups == nil || !*got.backups || len(got.attachments) != 1 || len(got.attachMedia) != 0 || got.resize != nil || got.series != "" {
		t.Fatalf("create plans %+v", got)
	}
}
