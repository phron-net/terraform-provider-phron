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
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"google.golang.org/protobuf/proto"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
	"github.com/phron-net/api/gen/zonhoren/phron/v1/phronv1connect"
)

// fakeFileSystemService is an in-process File System API. It answers a quote with `price` and refuses a create or a
// resize at any other price, as the API does. A File System answers PROVISIONING for `provisioning` more polls, then
// ACTIVE; a resize ends at the new size, or at the old one when refuseResize is set. A delete is refused while
// `pending` changes are not yet copied to the bucket, unless it discards them; a delete with failDelete ends in FAILED.
// A create is refused with ALREADY_EXISTS while a File System being deleted holds its name or bucket, for `deletingFor`
// refusals; a File System that is active holds them for good.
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
	pending      int
	quoteNote    string
	price        string
	accepted     string
	creates      int
	resizes      int
	deletingFor  int
	discards     []bool
}

func newFakeFileSystemService() *fakeFileSystemService {
	return &fakeFileSystemService{
		fss:    map[string]*phronv1.FileSystem{},
		mounts: map[string]*phronv1.Mount{},
		price:  "0.0421",
	}
}

// count is the number of File Systems the fake holds.
func (f *fakeFileSystemService) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.fss)
}

// cacheOf is the cache size of a File System the fake holds.
func (f *fakeFileSystemService) cacheOf(id string) int32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.fss[id].GetCacheSizeGib()
}

// acceptedPrice is the hourly price the last create or resize accepted.
func (f *fakeFileSystemService) acceptedPrice() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.accepted
}

// addDeleting puts a File System being deleted into the fake, holding the name and the bucket.
func (f *fakeFileSystemService) addDeleting(name, bucket string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextFS++
	id := fmt.Sprintf("fs-old-%d", f.nextFS)
	f.fss[id] = &phronv1.FileSystem{
		Id:     id,
		Name:   name,
		Bucket: bucket,
		State:  phronv1.FileSystemState_FILE_SYSTEM_STATE_DELETING,
	}
	return id
}

func (f *fakeFileSystemService) QuoteFileSystem(_ context.Context, _ *connect.Request[phronv1.QuoteFileSystemRequest]) (*connect.Response[phronv1.QuoteFileSystemResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.quoteNote != "" {
		return connect.NewResponse(&phronv1.QuoteFileSystemResponse{UnavailableReason: f.quoteNote}), nil
	}
	return connect.NewResponse(&phronv1.QuoteFileSystemResponse{
		Available: true,
		Price:     &phronv1.FileSystemPrice{Currency: "EUR", HourlyPrice: f.price},
	}), nil
}

func (f *fakeFileSystemService) CreateFileSystem(_ context.Context, req *connect.Request[phronv1.CreateFileSystemRequest]) (*connect.Response[phronv1.CreateFileSystemResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.creates++
	if req.Msg.GetAcceptedHourlyPrice() != f.price {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("the price changed to %s; quote again", f.price))
	}
	for _, old := range f.fss {
		if old.GetName() != req.Msg.GetName() && old.GetBucket() != req.Msg.GetBucket() {
			continue
		}
		if old.GetState() != phronv1.FileSystemState_FILE_SYSTEM_STATE_DELETING {
			return nil, connect.NewError(connect.CodeAlreadyExists, errFake)
		}
		if f.deletingFor > 0 {
			f.deletingFor--
			return nil, connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("a File System being deleted holds the name or the bucket"))
		}
		delete(f.fss, old.GetId())
	}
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

func (f *fakeFileSystemService) ListFileSystems(_ context.Context, req *connect.Request[phronv1.ListFileSystemsRequest]) (*connect.Response[phronv1.ListFileSystemsResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := &phronv1.ListFileSystemsResponse{Limit: 10}
	for _, fs := range f.fss {
		if req.Msg.GetWorkspaceId() == "" || fs.GetWorkspaceId() == req.Msg.GetWorkspaceId() || fs.GetWorkspaceId() == "" {
			out.FileSystems = append(out.FileSystems, proto.Clone(fs).(*phronv1.FileSystem))
		}
	}
	return connect.NewResponse(out), nil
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
	f.resizes++
	fs, ok := f.fss[req.Msg.GetFileSystemId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errFake)
	}
	if req.Msg.GetAcceptedHourlyPrice() != f.price {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("the price changed to %s; quote again", f.price))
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
	discard := req.Msg.GetDiscardUnexportedFiles()
	f.discards = append(f.discards, discard)
	if f.pending > 0 && !discard {
		return nil, connect.NewError(connect.CodeFailedPrecondition,
			fmt.Errorf("%d changes are not yet copied to the bucket and would be lost; wait until they are copied, or set discard_unexported_files", f.pending))
	}
	if discard {
		f.pending = 0
	}
	if f.failDelete {
		fs.State = phronv1.FileSystemState_FILE_SYSTEM_STATE_FAILED
		fs.StateReason = "the cache could not be removed"
	} else {
		fs.State = phronv1.FileSystemState_FILE_SYSTEM_STATE_DELETING
	}
	return connect.NewResponse(&phronv1.DeleteFileSystemResponse{FileSystem: proto.Clone(fs).(*phronv1.FileSystem)}), nil
}

// deletes is the discard flag of each delete the fake received, in order.
func (f *fakeFileSystemService) deletes() []bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]bool(nil), f.discards...)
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

// testFileSystemModel is a File System as a configuration plans it, at the price the fake quotes.
func testFileSystemModel(name string) *fileSystemModel {
	return &fileSystemModel{
		ID:                    types.StringUnknown(),
		Name:                  types.StringValue(name),
		WorkspaceID:           types.StringUnknown(),
		Location:              types.StringValue("hel1"),
		Bucket:                types.StringValue("uploads"),
		CacheSizeGiB:          types.Int64Value(50),
		AcceptedHourlyPrice:   types.StringValue("0.0421"),
		AcceptedCurrency:      types.StringValue("EUR"),
		DiscardUnexportedFile: types.BoolValue(false),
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

// The resources and the quote data source declare schemas the framework accepts; an invalid one fails the whole
// provider at plan time.
func TestFileSystemSchemasAreValid(t *testing.T) {
	ctx := context.Background()
	for name, r := range map[string]fwresource.Resource{
		"phron_file_system":       NewFileSystemResource(),
		"phron_file_system_mount": NewFileSystemMountResource(),
	} {
		var resp fwresource.SchemaResponse
		r.Schema(ctx, fwresource.SchemaRequest{}, &resp)
		if d := resp.Schema.ValidateImplementation(ctx); d.HasError() {
			t.Errorf("%s: schema is invalid: %v", name, d)
		}
	}
	var dresp datasource.SchemaResponse
	NewFileSystemQuoteDataSource().Schema(ctx, datasource.SchemaRequest{}, &dresp)
	if d := dresp.Schema.ValidateImplementation(ctx); d.HasError() {
		t.Errorf("phron_file_system_quote: schema is invalid: %v", d)
	}
}

// A File System is created at the accepted price, is attached to a stopped Server at the default path, resizes in
// place at the accepted price, and is destroyed after its Mount: the Server leaves the File System's Private Network
// with the Mount.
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
		t.Fatalf("create accepted price %q, want the configured 0.0421", got)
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
	if err := fsr.doUpdate(ctx, &resize, m); err != nil {
		t.Fatalf("resize: %v", err)
	}
	if resize.CacheSizeGiB.ValueInt64() != 60 || resize.State.ValueString() != "active" {
		t.Fatalf("resized File System: cache=%v state=%v", resize.CacheSizeGiB, resize.State)
	}

	if err := mr.doDelete(ctx, mt); err != nil {
		t.Fatalf("detach: %v", err)
	}
	if want := m.PrivateNetworkID.ValueString() + "/srv-1"; fmt.Sprint(srv.detachedNets()) != fmt.Sprint([]string{want}) {
		t.Fatalf("Server left the network %v, want %s", srv.detachedNets(), want)
	}
	if gone, err := mr.doRead(ctx, mt); err != nil || !gone {
		t.Fatalf("read after detach: gone=%v err=%v", gone, err)
	}

	if err := fsr.doDelete(ctx, m.ID.ValueString(), false); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if fake.count() != 0 {
		t.Fatalf("the File System is still there after delete")
	}
	if gone, err := fsr.doRead(ctx, m); err != nil || !gone {
		t.Fatalf("read after delete: gone=%v err=%v", gone, err)
	}
}

// A create or a resize at a price the API no longer has is refused, and nothing changes.
func TestFileSystemStalePriceIsRefused(t *testing.T) {
	ctx := context.Background()
	fake := newFakeFileSystemService()
	fsr := &fileSystemResource{clients: newFileSystemTestClients(t, &fakeNetworkServer{}, fake)}

	m := testFileSystemModel("shared")
	fake.price = "0.0500"
	if err := fsr.doCreate(ctx, m); err == nil || !strings.Contains(err.Error(), "the price changed") {
		t.Fatalf("create at a stale price: got %v, want the refusal", err)
	}
	if fake.count() != 0 {
		t.Fatalf("a refused create must create nothing")
	}

	fake.price = "0.0421"
	if err := fsr.doCreate(ctx, m); err != nil {
		t.Fatalf("create at the price in force: %v", err)
	}
	fake.price = "0.0500"
	resize := *m
	resize.CacheSizeGiB = types.Int64Value(60)
	if err := fsr.doUpdate(ctx, &resize, m); err == nil || !strings.Contains(err.Error(), "the price changed") {
		t.Fatalf("resize at a stale price: got %v, want the refusal", err)
	}
	if got := fake.cacheOf(m.ID.ValueString()); got != 50 {
		t.Fatalf("a refused resize changed the cache to %d GiB", got)
	}
}

// A change of the accepted price or of the discard flag alone changes the state and calls nothing.
func TestFileSystemUpdateWithoutResizeCallsNothing(t *testing.T) {
	ctx := context.Background()
	fake := newFakeFileSystemService()
	fsr := &fileSystemResource{clients: newFileSystemTestClients(t, &fakeNetworkServer{}, fake)}

	m := testFileSystemModel("shared")
	if err := fsr.doCreate(ctx, m); err != nil {
		t.Fatalf("create: %v", err)
	}
	plan := *m
	plan.ID, plan.State, plan.HourlyPrice = types.StringUnknown(), types.StringUnknown(), types.StringUnknown()
	plan.DiscardUnexportedFile = types.BoolValue(true)
	if err := fsr.doUpdate(ctx, &plan, m); err != nil {
		t.Fatalf("update: %v", err)
	}
	if fake.resizes != 0 {
		t.Fatalf("a change without a new cache size resized the File System %d times", fake.resizes)
	}
	if plan.ID.ValueString() != m.ID.ValueString() || plan.State.ValueString() != "active" || plan.HourlyPrice.ValueString() != "0.0421" {
		t.Fatalf("the computed attributes must come from the File System: %+v", plan)
	}
}

// The discard flag decides whether a delete may throw away the files not yet copied to the bucket.
func TestFileSystemDeleteDiscardsUnexportedFilesOnlyWhenAsked(t *testing.T) {
	ctx := context.Background()
	fake := newFakeFileSystemService()
	fsr := &fileSystemResource{clients: newFileSystemTestClients(t, &fakeNetworkServer{}, fake)}

	m := testFileSystemModel("shared")
	if err := fsr.doCreate(ctx, m); err != nil {
		t.Fatalf("create: %v", err)
	}
	fake.mu.Lock()
	fake.pending = 3
	fake.mu.Unlock()

	if err := fsr.doDelete(ctx, m.ID.ValueString(), false); err == nil || !strings.Contains(err.Error(), "would be lost") {
		t.Fatalf("delete without discard: got %v, want the refusal naming the changes", err)
	}
	if err := fsr.doDelete(ctx, m.ID.ValueString(), true); err != nil {
		t.Fatalf("delete with discard: %v", err)
	}
	if got := fake.deletes(); fmt.Sprint(got) != "[false true]" {
		t.Fatalf("discard flags sent: %v, want [false true]", got)
	}
}

// An imported File System has no discard flag in the state; reading it sets the default.
func TestFileSystemReadSetsTheDiscardDefault(t *testing.T) {
	ctx := context.Background()
	fake := newFakeFileSystemService()
	fsr := &fileSystemResource{clients: newFileSystemTestClients(t, &fakeNetworkServer{}, fake)}

	m := testFileSystemModel("shared")
	if err := fsr.doCreate(ctx, m); err != nil {
		t.Fatalf("create: %v", err)
	}
	imported := &fileSystemModel{ID: types.StringValue(m.ID.ValueString()), DiscardUnexportedFile: types.BoolNull()}
	if gone, err := fsr.doRead(ctx, imported); err != nil || gone {
		t.Fatalf("read: gone=%v err=%v", gone, err)
	}
	if imported.DiscardUnexportedFile.IsNull() || imported.DiscardUnexportedFile.ValueBool() {
		t.Fatalf("discard after import = %v, want false", imported.DiscardUnexportedFile)
	}
}

// A create refused with ALREADY_EXISTS while a File System being deleted holds the name is sent again until that
// File System is gone.
func TestFileSystemCreateWaitsForAFileSystemBeingDeleted(t *testing.T) {
	ctx := context.Background()
	fake := newFakeFileSystemService()
	fake.addDeleting("shared", "uploads")
	fake.deletingFor = 2
	fsr := &fileSystemResource{clients: newFileSystemTestClients(t, &fakeNetworkServer{}, fake)}

	m := testFileSystemModel("shared")
	if err := fsr.doCreate(ctx, m); err != nil {
		t.Fatalf("create: %v", err)
	}
	if m.State.ValueString() != "active" {
		t.Fatalf("state %v, want active", m.State)
	}
	fake.mu.Lock()
	creates := fake.creates
	fake.mu.Unlock()
	if creates != 3 {
		t.Fatalf("creates sent: %d, want 3 (two refusals, then the create)", creates)
	}
}

// The wait for a File System being deleted is bounded: after it, the error says what still holds the name.
func TestFileSystemCreateGivesUpOnAFileSystemThatNeverGoes(t *testing.T) {
	old := fileSystemNameWait
	fileSystemNameWait = 50 * time.Millisecond
	t.Cleanup(func() { fileSystemNameWait = old })

	ctx := context.Background()
	fake := newFakeFileSystemService()
	fake.addDeleting("shared", "uploads")
	fake.deletingFor = 1 << 30
	fsr := &fileSystemResource{clients: newFileSystemTestClients(t, &fakeNetworkServer{}, fake)}

	err := fsr.doCreate(ctx, testFileSystemModel("shared"))
	if err == nil || !strings.Contains(err.Error(), "still held by a File System being deleted") {
		t.Fatalf("create: got %v, want the bounded refusal", err)
	}
}

// A refusal with no File System being deleted behind it is a real conflict and is not waited for.
func TestFileSystemCreateReturnsARealConflictAtOnce(t *testing.T) {
	ctx := context.Background()
	fake := newFakeFileSystemService()
	fsr := &fileSystemResource{clients: newFileSystemTestClients(t, &fakeNetworkServer{}, fake)}

	if err := fsr.doCreate(ctx, testFileSystemModel("shared")); err != nil {
		t.Fatalf("first create: %v", err)
	}
	err := fsr.doCreate(ctx, testFileSystemModel("shared"))
	if err == nil || !strings.Contains(err.Error(), "already_exists") {
		t.Fatalf("second create: got %v, want the conflict", err)
	}
	fake.mu.Lock()
	creates := fake.creates
	fake.mu.Unlock()
	if creates != 2 {
		t.Fatalf("creates sent: %d, want 2 (no retry)", creates)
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
	err := fsr.doDelete(ctx, m.ID.ValueString(), false)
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

// testAccFileSystemConfig prices the File System with the quote data source and passes the price as the accepted one.
func testAccFileSystemConfig(bucket, location string, cacheGiB int) string {
	return fmt.Sprintf(`
provider "phron" {}

data "phron_file_system_quote" "test" {
  location       = %q
  cache_size_gib = %d
}

resource "phron_file_system" "test" {
  name                  = "tf-acc-fs"
  location              = %q
  bucket                = %q
  cache_size_gib        = %d
  accepted_hourly_price = data.phron_file_system_quote.test.hourly_price
  accepted_currency     = data.phron_file_system_quote.test.currency
}
`, location, cacheGiB, location, bucket, cacheGiB)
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
