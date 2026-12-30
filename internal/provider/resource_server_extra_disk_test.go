package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

func (f *fakeServerService) AddServerDisk(_ context.Context, req *connect.Request[phronv1.AddServerDiskRequest]) (*connect.Response[phronv1.AddServerDiskResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.servers[req.Msg.GetServerId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	if s.State != phronv1.ServerState_SERVER_STATE_STOPPED {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errFake)
	}
	id := fmt.Sprintf("disk-%d", len(s.ExtraDisks)+1)
	s.ExtraDisks = append(s.ExtraDisks, &phronv1.ServerExtraDisk{Id: id, Gib: req.Msg.GetGib(), Serial: "serial-" + id})
	return connect.NewResponse(&phronv1.AddServerDiskResponse{Server: s}), nil
}

func (f *fakeServerService) DeleteServerDisk(_ context.Context, req *connect.Request[phronv1.DeleteServerDiskRequest]) (*connect.Response[phronv1.DeleteServerDiskResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.servers[req.Msg.GetServerId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	s.ExtraDisks = slices.DeleteFunc(s.ExtraDisks, func(d *phronv1.ServerExtraDisk) bool { return d.GetId() == req.Msg.GetDiskId() })
	return connect.NewResponse(&phronv1.DeleteServerDiskResponse{Server: s}), nil
}

func TestServerDiskAddReadDelete(t *testing.T) {
	ctx := context.Background()
	f := newFakeServerService()
	f.servers["srv-1"] = &phronv1.Server{Id: "srv-1", State: phronv1.ServerState_SERVER_STATE_STOPPED,
		ExtraDisks: []*phronv1.ServerExtraDisk{{Id: "disk-1", Gib: 100}}}
	r := &serverDiskResource{clients: newTestClients(t, f, nil)}

	m := &serverDiskModel{ServerID: types.StringValue("srv-1"), GiB: types.Int64Value(100)}
	if err := r.add(ctx, m); err != nil {
		t.Fatal(err)
	}
	// The new disk, not the one of the same size the Server had.
	if m.ID.ValueString() != "disk-2" || m.Serial.ValueString() != "serial-disk-2" {
		t.Fatalf("added %s %s", m.ID, m.Serial)
	}
	if gone, err := r.read(ctx, m); err != nil || gone {
		t.Fatal(gone, err)
	}
	if err := r.delete(ctx, m); err != nil {
		t.Fatal(err)
	}
	if gone, err := r.read(ctx, m); err != nil || !gone {
		t.Fatal(gone, err)
	}

	f.servers["srv-1"].State = phronv1.ServerState_SERVER_STATE_RUNNING
	if err := r.add(ctx, m); err == nil || !strings.Contains(describe(err), "failed_precondition") {
		t.Fatalf("a running Server: %v", err)
	}
}

func TestPlanExtraDisks(t *testing.T) {
	gibs := func(sizes ...int64) types.List {
		v := []attr.Value{}
		for _, s := range sizes {
			v = append(v, types.Int64Value(s))
		}
		return types.ListValueMust(types.Int64Type, v)
	}
	has := extraDisksValue([]*phronv1.ServerExtraDisk{{Id: "a", Gib: 100}, {Id: "b", Gib: 50}})
	none := types.ListNull(types.Int64Type)
	for name, c := range map[string]struct {
		plan, prior types.List
		refused     bool
	}{
		"unchanged":           {gibs(100), gibs(100), false},
		"removed":             {none, gibs(100), false},
		"imported":            {gibs(100), none, false},
		"one of them dropped": {gibs(50), gibs(100, 50), false},
		"added":               {gibs(100, 100), gibs(100), true},
		"resized":             {gibs(200), gibs(100), true},
	} {
		var diags diag.Diagnostics
		planExtraDisks(context.Background(), &diags, &serverModel{ExtraDiskGiB: c.plan}, &serverModel{ExtraDiskGiB: c.prior, ExtraDisks: has})
		if diags.HasError() != c.refused {
			t.Errorf("%s: refused = %v", name, diags.HasError())
		}
	}
}

// extra_disk_gib is sent with the create, and the disks the Server reports are read.
func TestServerCreateWithExtraDisks(t *testing.T) {
	fake := newFakeServerService()
	r := &serverResource{clients: newTestClients(t, fake, nil)}
	m := testServerModel()
	m.ExtraDiskGiB = types.ListValueMust(types.Int64Type, []attr.Value{types.Int64Value(100), types.Int64Value(20)})
	if err := r.doCreate(context.Background(), m, &diag.Diagnostics{}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if got := fake.lastCreate.GetExtraDiskGib(); !slices.Equal(got, []int32{100, 20}) {
		t.Fatalf("extra_disk_gib sent as %v", got)
	}
}
