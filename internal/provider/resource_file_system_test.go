package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"google.golang.org/protobuf/proto"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
	"github.com/phron-net/api/gen/zonhoren/phron/v1/phronv1connect"
)

// fakeFileSystemService is an in-process File System API. A File System answers PROVISIONING for `provisioning` more
// polls, then ACTIVE; a resize ends at the new size, or at the old one when refuseResize is set (the API settles a
// refused shrink back at its size); a delete ends in FAILED with a reason when failDelete is set.
type fakeFileSystemService struct {
	phronv1connect.UnimplementedFileSystemServiceHandler

	mu           sync.Mutex
	fss          map[string]*phronv1.FileSystem
	mounts       map[string]*phronv1.Mount
	nextFS       int
	nextMount    int
	provisioning int
	refuseResize bool
	failDelete   bool
	quoteNote    string
	accepted     string
}

func newFakeFileSystemService() *fakeFileSystemService {
	return &fakeFileSystemService{fss: map[string]*phronv1.FileSystem{}, mounts: map[string]*phronv1.Mount{}}
}

// count is the number of File Systems the fake holds.
func (f *fakeFileSystemService) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.fss)
}

// acceptedPrice is the hourly price the last create or resize accepted.
func (f *fakeFileSystemService) acceptedPrice() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.accepted
}

func (f *fakeFileSystemService) QuoteFileSystem(_ context.Context, _ *connect.Request[phronv1.QuoteFileSystemRequest]) (*connect.Response[phronv1.QuoteFileSystemResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.quoteNote != "" {
		return connect.NewResponse(&phronv1.QuoteFileSystemResponse{UnavailableReason: f.quoteNote}), nil
	}
	return connect.NewResponse(&phronv1.QuoteFileSystemResponse{
		Available: true,
		Price:     &phronv1.FileSystemPrice{Currency: "EUR", HourlyPrice: "0.0421"},
	}), nil
}

func (f *fakeFileSystemService) CreateFileSystem(_ context.Context, req *connect.Request[phronv1.CreateFileSystemRequest]) (*connect.Response[phronv1.CreateFileSystemResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextFS++
	id := fmt.Sprintf("fs-%d", f.nextFS)
	fs := &phronv1.FileSystem{
		Id:               id,
		Name:             req.Msg.GetName(),
		WorkspaceId:      "ws-1",
		Location:         req.Msg.GetLocation(),
		Bucket:           req.Msg.GetBucket(),
		CacheSizeGib:     req.Msg.GetCacheSizeGib(),
		State:            phronv1.FileSystemState_FILE_SYSTEM_STATE_PROVISIONING,
		PrivateNetworkId: "pn-" + id,
		StorageKeyId:     "key-" + id,
		Price:            &phronv1.FileSystemPrice{Currency: req.Msg.GetAcceptedCurrency(), HourlyPrice: req.Msg.GetAcceptedHourlyPrice()},
	}
	f.fss[id] = fs
	f.accepted = req.Msg.GetAcceptedHourlyPrice()
	return connect.NewResponse(&phronv1.CreateFileSystemResponse{FileSystem: proto.Clone(fs).(*phronv1.FileSystem)}), nil
}

func (f *fakeFileSystemService) GetFileSystem(_ context.Context, req *connect.Request[phronv1.GetFileSystemRequest]) (*connect.Response[phronv1.GetFileSystemResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := req.Msg.GetFileSystemId()
	fs, ok := f.fss[id]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	switch fs.GetState() {
	case phronv1.FileSystemState_FILE_SYSTEM_STATE_PROVISIONING:
		if f.provisioning > 0 {
			f.provisioning--
		} else {
			fs.State = phronv1.FileSystemState_FILE_SYSTEM_STATE_ACTIVE
		}
	case phronv1.FileSystemState_FILE_SYSTEM_STATE_RESIZING:
		fs.State = phronv1.FileSystemState_FILE_SYSTEM_STATE_ACTIVE
	case phronv1.FileSystemState_FILE_SYSTEM_STATE_DELETING:
		delete(f.fss, id)
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	return connect.NewResponse(&phronv1.GetFileSystemResponse{FileSystem: proto.Clone(fs).(*phronv1.FileSystem)}), nil
}

func (f *fakeFileSystemService) ResizeFileSystem(_ context.Context, req *connect.Request[phronv1.ResizeFileSystemRequest]) (*connect.Response[phronv1.ResizeFileSystemResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fs, ok := f.fss[req.Msg.GetFileSystemId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	if !f.refuseResize {
		fs.CacheSizeGib = req.Msg.GetCacheSizeGib()
	}
	fs.State = phronv1.FileSystemState_FILE_SYSTEM_STATE_RESIZING
	f.accepted = req.Msg.GetAcceptedHourlyPrice()
	return connect.NewResponse(&phronv1.ResizeFileSystemResponse{FileSystem: proto.Clone(fs).(*phronv1.FileSystem)}), nil
}

func (f *fakeFileSystemService) DeleteFileSystem(_ context.Context, req *connect.Request[phronv1.DeleteFileSystemRequest]) (*connect.Response[phronv1.DeleteFileSystemResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fs, ok := f.fss[req.Msg.GetFileSystemId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	if f.failDelete {
		fs.State = phronv1.FileSystemState_FILE_SYSTEM_STATE_FAILED
		fs.StateReason = "the cache could not be removed"
	} else {
		fs.State = phronv1.FileSystemState_FILE_SYSTEM_STATE_DELETING
	}
	return connect.NewResponse(&phronv1.DeleteFileSystemResponse{FileSystem: proto.Clone(fs).(*phronv1.FileSystem)}), nil
}

func (f *fakeFileSystemService) AttachMount(_ context.Context, req *connect.Request[phronv1.AttachMountRequest]) (*connect.Response[phronv1.AttachMountResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fs, ok := f.fss[req.Msg.GetFileSystemId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	f.nextMount++
	path := req.Msg.GetPath()
	if path == "" {
		path = "/mnt/" + fs.GetName()
	}
	mt := &phronv1.Mount{
		Id:           fmt.Sprintf("mnt-%d", f.nextMount),
		FileSystemId: fs.GetId(),
		ServerId:     req.Msg.GetServerId(),
		Path:         path,
		State:        phronv1.MountState_MOUNT_STATE_ATTACHED,
	}
	f.mounts[mt.GetId()] = mt
	return connect.NewResponse(&phronv1.AttachMountResponse{Mount: proto.Clone(mt).(*phronv1.Mount)}), nil
}

func (f *fakeFileSystemService) DetachMount(_ context.Context, req *connect.Request[phronv1.DetachMountRequest]) (*connect.Response[phronv1.DetachMountResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	mt, ok := f.mounts[req.Msg.GetMountId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	delete(f.mounts, mt.GetId())
	out := proto.Clone(mt).(*phronv1.Mount)
	out.State = phronv1.MountState_MOUNT_STATE_DETACHING
	return connect.NewResponse(&phronv1.DetachMountResponse{Mount: out}), nil
}

func (f *fakeFileSystemService) ListMounts(_ context.Context, req *connect.Request[phronv1.ListMountsRequest]) (*connect.Response[phronv1.ListMountsResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := &phronv1.ListMountsResponse{}
	for _, mt := range f.mounts {
		if mt.GetFileSystemId() == req.Msg.GetFileSystemId() {
			out.Mounts = append(out.Mounts, proto.Clone(mt).(*phronv1.Mount))
		}
	}
	return connect.NewResponse(out), nil
}

// fakeNetworkServer records the Private Network detaches a Mount's destroy makes.
type fakeNetworkServer struct {
	phronv1connect.UnimplementedServerServiceHandler

	mu       sync.Mutex
	detached []string
}

// detachedNets is "<private network id>/<server id>" for each detach, in order.
func (f *fakeNetworkServer) detachedNets() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.detached...)
}

func (f *fakeNetworkServer) DetachServerFromPrivateNetwork(_ context.Context, req *connect.Request[phronv1.DetachServerFromPrivateNetworkRequest]) (*connect.Response[phronv1.DetachServerFromPrivateNetworkResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.detached = append(f.detached, req.Msg.GetPrivateNetworkId()+"/"+req.Msg.GetServerId())
	return connect.NewResponse(&phronv1.DetachServerFromPrivateNetworkResponse{}), nil
}

// newFileSystemTestClients serves the given Server and File System handlers over httptest and returns clients that
// talk to them with the provider's JSON Connect protocol.
func newFileSystemTestClients(t *testing.T, srv phronv1connect.ServerServiceHandler, fs phronv1connect.FileSystemServiceHandler) *Clients {
	t.Helper()
	mux := http.NewServeMux()
	p, h := phronv1connect.NewServerServiceHandler(srv)
	mux.Handle(p, h)
	p, h = phronv1connect.NewFileSystemServiceHandler(fs)
	mux.Handle(p, h)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return NewClients(ts.Client(), ts.URL)
}

func testFileSystemModel(name string) *fileSystemModel {
	return &fileSystemModel{
		ID:           types.StringUnknown(),
		Name:         types.StringValue(name),
		WorkspaceID:  types.StringUnknown(),
		Location:     types.StringValue("hel1"),
		Bucket:       types.StringValue("uploads"),
		CacheSizeGiB: types.Int64Value(50),
	}
}

func TestValidCacheSizeGiB(t *testing.T) {
	for n, want := range map[int64]bool{
		0: false, 49: false, 50: true, 55: false, 60: true,
		2040: true, 2041: false, 2045: false, 2048: true, 2050: false,
	} {
		if got := validCacheSizeGiB(n); got != want {
			t.Errorf("validCacheSizeGiB(%d) = %v, want %v", n, got, want)
		}
	}
}

func TestValidMountPath(t *testing.T) {
	for p, want := range map[string]bool{
		"/mnt/shared":  true,
		"/srv/a.b_c-d": true,
		"":             false,
		"mnt/shared":   false,
		"/mnt/shared/": false,
		" /mnt/shared": false,
		"/mnt/sh ared": false,
		"/mnt/ü":       false,
		"/":            false,
	} {
		if got := validMountPath(p); got != want {
			t.Errorf("validMountPath(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestParseMountImportID(t *testing.T) {
	for _, c := range []struct {
		id, fsID, mountID string
		ok                bool
	}{
		{"fs-1/mnt-1", "fs-1", "mnt-1", true},
		{"fs-1", "", "", false},
		{"/mnt-1", "", "", false},
		{"fs-1/", "", "", false},
	} {
		fsID, mountID, err := parseMountImportID(c.id)
		if (err == nil) != c.ok || fsID != c.fsID || mountID != c.mountID {
			t.Errorf("parseMountImportID(%q) = %q, %q, %v; want %q, %q, ok=%v", c.id, fsID, mountID, err, c.fsID, c.mountID, c.ok)
		}
	}
}

// A create, a resize or a change ends when the File System serves its Mounts; the states that end it in failure
// carry the reason, and the others keep the wait going.
func TestFileSystemSettled(t *testing.T) {
	for _, c := range []struct {
		state phronv1.FileSystemState
		done  bool
		err   bool
	}{
		{phronv1.FileSystemState_FILE_SYSTEM_STATE_ACTIVE, true, false},
		{phronv1.FileSystemState_FILE_SYSTEM_STATE_DEGRADED, true, false},
		{phronv1.FileSystemState_FILE_SYSTEM_STATE_PROVISIONING, false, false},
		{phronv1.FileSystemState_FILE_SYSTEM_STATE_RESIZING, false, false},
		{phronv1.FileSystemState_FILE_SYSTEM_STATE_FAILED, false, true},
		{phronv1.FileSystemState_FILE_SYSTEM_STATE_STOPPED, false, true},
		{phronv1.FileSystemState_FILE_SYSTEM_STATE_DELETING, false, true},
	} {
		done, err := fileSystemSettled(&phronv1.FileSystem{State: c.state, StateReason: "why"})
		if done != c.done || (err != nil) != c.err {
			t.Errorf("state %v: done=%v err=%v, want done=%v err=%v", c.state, done, err, c.done, c.err)
		}
	}
}

func TestFileSystemGone(t *testing.T) {
	for _, c := range []struct {
		state phronv1.FileSystemState
		gone  bool
	}{
		{phronv1.FileSystemState_FILE_SYSTEM_STATE_ACTIVE, false},
		{phronv1.FileSystemState_FILE_SYSTEM_STATE_RESIZING, false},
		{phronv1.FileSystemState_FILE_SYSTEM_STATE_DELETING, true},
		{phronv1.FileSystemState_FILE_SYSTEM_STATE_FAILED, true},
	} {
		if got := fileSystemGone(&phronv1.FileSystem{State: c.state}); got != c.gone {
			t.Errorf("fileSystemGone(%v) = %v, want %v", c.state, got, c.gone)
		}
	}
}

func TestApplyFileSystem(t *testing.T) {
	var m fileSystemModel
	applyFileSystem(&m, &phronv1.FileSystem{
		Id:               "fs-1",
		Name:             "shared",
		WorkspaceId:      "ws-1",
		Location:         "fsn1",
		Bucket:           "uploads",
		CacheSizeGib:     50,
		State:            phronv1.FileSystemState_FILE_SYSTEM_STATE_ACTIVE,
		PrivateNetworkId: "pn-1",
		StorageKeyId:     "key-1",
		Price:            &phronv1.FileSystemPrice{Currency: "EUR", HourlyPrice: "0.01"},
	})
	if m.ID.ValueString() != "fs-1" || m.Name.ValueString() != "shared" || m.Bucket.ValueString() != "uploads" {
		t.Errorf("identity not copied: %+v", m)
	}
	if m.CacheSizeGiB.ValueInt64() != 50 || m.State.ValueString() != "active" {
		t.Errorf("cache or state not copied: cache=%v state=%v", m.CacheSizeGiB, m.State)
	}
	if m.HourlyPrice.ValueString() != "0.01" || m.Currency.ValueString() != "EUR" {
		t.Errorf("price not copied: %v %v", m.HourlyPrice, m.Currency)
	}
	if m.PrivateNetworkID.ValueString() != "pn-1" || m.StorageKeyID.ValueString() != "key-1" {
		t.Errorf("network or key not copied: %v %v", m.PrivateNetworkID, m.StorageKeyID)
	}
}

func TestApplyFileSystemMount(t *testing.T) {
	var m fileSystemMountModel
	applyFileSystemMount(&m, &phronv1.Mount{
		Id:           "mnt-1",
		FileSystemId: "fs-1",
		ServerId:     "srv-1",
		Path:         "/mnt/shared",
		State:        phronv1.MountState_MOUNT_STATE_ATTACHED,
	})
	if m.ID.ValueString() != "mnt-1" || m.FileSystemID.ValueString() != "fs-1" || m.ServerID.ValueString() != "srv-1" {
		t.Errorf("identity not copied: %+v", m)
	}
	if m.Path.ValueString() != "/mnt/shared" || m.State.ValueString() != "attached" {
		t.Errorf("path or state not copied: %v %v", m.Path, m.State)
	}
}

// Both resources declare a schema the framework accepts; an invalid one fails the whole provider at plan time.
func TestFileSystemSchemasAreValid(t *testing.T) {
	for name, r := range map[string]fwresource.Resource{
		"phron_file_system":       NewFileSystemResource(),
		"phron_file_system_mount": NewFileSystemMountResource(),
	} {
		var resp fwresource.SchemaResponse
		r.Schema(context.Background(), fwresource.SchemaRequest{}, &resp)
		if d := resp.Schema.ValidateImplementation(context.Background()); d.HasError() {
			t.Errorf("%s: schema is invalid: %v", name, d)
		}
	}
}

// A File System is created at the price the quote named, is attached to a stopped Server at the default path, resizes in place,
// and is destroyed after its Mount: the Server leaves the File System's Private Network with the Mount.
func TestFileSystemLifecycle(t *testing.T) {
	ctx := context.Background()
	fake := newFakeFileSystemService()
	fake.provisioning = 2
	srv := &fakeNetworkServer{}
	clients := newFileSystemTestClients(t, srv, fake)
	fsr := &fileSystemResource{clients: clients}
	mr := &fileSystemMountResource{clients: clients}

	m := testFileSystemModel("shared")
	if err := fsr.doCreate(ctx, m); err != nil {
		t.Fatalf("create: %v", err)
	}
	if m.State.ValueString() != "active" || m.CacheSizeGiB.ValueInt64() != 50 {
		t.Fatalf("created File System: state=%v cache=%v", m.State, m.CacheSizeGiB)
	}
	if m.HourlyPrice.ValueString() != "0.0421" || m.Currency.ValueString() != "EUR" {
		t.Fatalf("price not recorded: %v %v", m.HourlyPrice, m.Currency)
	}
	if got := fake.acceptedPrice(); got != "0.0421" {
		t.Fatalf("create accepted price %q, want the quoted 0.0421", got)
	}

	mt := &fileSystemMountModel{
		ID:           types.StringUnknown(),
		FileSystemID: m.ID,
		ServerID:     types.StringValue("srv-1"),
		Path:         types.StringUnknown(),
	}
	if err := mr.doCreate(ctx, mt); err != nil {
		t.Fatalf("attach: %v", err)
	}
	if mt.Path.ValueString() != "/mnt/shared" || mt.State.ValueString() != "attached" {
		t.Fatalf("attached Mount: path=%v state=%v", mt.Path, mt.State)
	}

	read := *m
	if gone, err := fsr.doRead(ctx, &read); err != nil || gone {
		t.Fatalf("read after create: gone=%v err=%v", gone, err)
	}

	resize := *m
	resize.CacheSizeGiB = types.Int64Value(60)
	if err := fsr.doResize(ctx, &resize); err != nil {
		t.Fatalf("resize: %v", err)
	}
	if resize.CacheSizeGiB.ValueInt64() != 60 || resize.State.ValueString() != "active" {
		t.Fatalf("resized File System: cache=%v state=%v", resize.CacheSizeGiB, resize.State)
	}

	if err := mr.doDelete(ctx, mt); err != nil {
		t.Fatalf("detach: %v", err)
	}
	if want := []string{m.PrivateNetworkID.ValueString() + "/srv-1"}; fmt.Sprint(srv.detachedNets()) != fmt.Sprint(want) {
		t.Fatalf("Server left the network %v, want %v", srv.detachedNets(), want)
	}
	if gone, err := mr.doRead(ctx, mt); err != nil || !gone {
		t.Fatalf("read after detach: gone=%v err=%v", gone, err)
	}

	if err := fsr.doDelete(ctx, m.ID.ValueString()); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if fake.count() != 0 {
		t.Fatalf("the File System is still there after delete")
	}
	if gone, err := fsr.doRead(ctx, m); err != nil || !gone {
		t.Fatalf("read after delete: gone=%v err=%v", gone, err)
	}
}

func TestFileSystemCreateRefusedWhenNotAvailable(t *testing.T) {
	fake := newFakeFileSystemService()
	fake.quoteNote = "the Location has no room for a cache of this size"
	fsr := &fileSystemResource{clients: newFileSystemTestClients(t, &fakeNetworkServer{}, fake)}

	err := fsr.doCreate(context.Background(), testFileSystemModel("shared"))
	if err == nil || !strings.Contains(err.Error(), "no room") {
		t.Fatalf("create: got %v, want the quote's reason", err)
	}
	if fake.count() != 0 {
		t.Fatalf("a refused quote must create nothing")
	}
}

// A shrink the API refuses settles the File System back at its old size; the resize must report that, not succeed.
func TestFileSystemShrinkRefusedSettlesAtOldSize(t *testing.T) {
	ctx := context.Background()
	fake := newFakeFileSystemService()
	fsr := &fileSystemResource{clients: newFileSystemTestClients(t, &fakeNetworkServer{}, fake)}

	m := testFileSystemModel("shared")
	m.CacheSizeGiB = types.Int64Value(100)
	if err := fsr.doCreate(ctx, m); err != nil {
		t.Fatalf("create: %v", err)
	}

	fake.mu.Lock()
	fake.refuseResize = true
	fake.mu.Unlock()
	shrink := *m
	shrink.CacheSizeGiB = types.Int64Value(50)
	err := fsr.doResize(ctx, &shrink)
	if err == nil || !strings.Contains(err.Error(), "kept its 100 GiB cache") {
		t.Fatalf("shrink: got %v, want the refusal at 100 GiB", err)
	}
	if shrink.CacheSizeGiB.ValueInt64() != 100 {
		t.Fatalf("the model must hold the size the File System kept, got %v", shrink.CacheSizeGiB)
	}
}

// A delete the API ends in FAILED is an error with its reason, not a wait to the timeout.
func TestFileSystemDeleteFailureIsReported(t *testing.T) {
	old := fileSystemDeleteTimeout
	fileSystemDeleteTimeout = 5 * time.Second
	t.Cleanup(func() { fileSystemDeleteTimeout = old })

	ctx := context.Background()
	fake := newFakeFileSystemService()
	fsr := &fileSystemResource{clients: newFileSystemTestClients(t, &fakeNetworkServer{}, fake)}
	m := testFileSystemModel("shared")
	if err := fsr.doCreate(ctx, m); err != nil {
		t.Fatalf("create: %v", err)
	}

	fake.mu.Lock()
	fake.failDelete = true
	fake.mu.Unlock()
	err := fsr.doDelete(ctx, m.ID.ValueString())
	if err == nil || !strings.Contains(err.Error(), "the cache could not be removed") {
		t.Fatalf("delete: got %v, want the failure with its reason", err)
	}
}

// The File System acceptance tests need a bucket that already exists (its full name), which the test does not
// destroy, and a Location (fsn1 or hel1). The Mount test also needs a stopped Server in that Location.
func testAccFileSystemEnv(t *testing.T) (bucket, location string) {
	t.Helper()
	bucket, location = os.Getenv("PHRON_TEST_BUCKET"), os.Getenv("PHRON_TEST_LOCATION")
	if bucket == "" || location == "" {
		t.Skip("set PHRON_TEST_BUCKET (an existing bucket's full name) and PHRON_TEST_LOCATION (fsn1 or hel1)")
	}
	return bucket, location
}

func testAccFileSystemConfig(bucket, location string, cacheGiB int) string {
	return fmt.Sprintf(`
provider "phron" {}

resource "phron_file_system" "test" {
  name           = "tf-acc-fs"
  location       = %q
  bucket         = %q
  cache_size_gib = %d
}
`, location, bucket, cacheGiB)
}

func TestAccFileSystem(t *testing.T) {
	bucket, location := testAccFileSystemEnv(t)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: testAccFileSystemConfig(bucket, location, 50),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("phron_file_system.test", "state", "active"),
					resource.TestCheckResourceAttr("phron_file_system.test", "cache_size_gib", "50"),
					resource.TestCheckResourceAttrSet("phron_file_system.test", "private_network_id"),
				),
			},
			{
				Config: testAccFileSystemConfig(bucket, location, 60),
				Check:  resource.TestCheckResourceAttr("phron_file_system.test", "cache_size_gib", "60"),
			},
		},
	})
}

func TestAccFileSystemMount(t *testing.T) {
	bucket, location := testAccFileSystemEnv(t)
	serverID := os.Getenv("PHRON_TEST_STOPPED_SERVER_ID")
	if serverID == "" {
		t.Skip("set PHRON_TEST_STOPPED_SERVER_ID to a stopped Server in the same Location")
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: testAccFileSystemConfig(bucket, location, 50) + fmt.Sprintf(`
resource "phron_file_system_mount" "test" {
  file_system_id = phron_file_system.test.id
  server_id      = %q
}
`, serverID),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("phron_file_system_mount.test", "path", "/mnt/tf-acc-fs"),
					resource.TestCheckResourceAttr("phron_file_system_mount.test", "state", "attached"),
				),
			},
		},
	})
}
