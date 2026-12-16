package provider

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
	"github.com/phron-net/api/gen/zonhoren/phron/v1/phronv1connect"
)

// fakeWorkspaceService is an in-memory WorkspaceService of one Organization: the default Workspace "ws-default" and
// the ones created. It keeps the contract's rules the provider relies on: a create is idempotent on request_id, a
// name is unique (case-insensitive), the default Workspace cannot be deleted, and an empty external_ref clears it.
type fakeWorkspaceService struct {
	phronv1connect.UnimplementedWorkspaceServiceHandler

	mu         sync.Mutex
	workspaces []*phronv1.Workspace
	byRequest  map[string]*phronv1.Workspace
	next       int
}

func newFakeWorkspaceService() *fakeWorkspaceService {
	return &fakeWorkspaceService{
		workspaces: []*phronv1.Workspace{{Id: "ws-default", Name: "Default Workspace", Slug: "default", IsDefault: true, State: phronv1.WorkspaceState_WORKSPACE_STATE_ACTIVE}},
		byRequest:  map[string]*phronv1.Workspace{},
	}
}

// find returns the Workspace with the id, or nil. Callers hold f.mu.
func (f *fakeWorkspaceService) find(id string) *phronv1.Workspace {
	for _, w := range f.workspaces {
		if w.GetId() == id {
			return w
		}
	}
	return nil
}

// nameTaken reports whether another Workspace has the name (case-insensitive). Callers hold f.mu.
func (f *fakeWorkspaceService) nameTaken(name string, exceptID string) bool {
	for _, w := range f.workspaces {
		if w.GetId() != exceptID && strings.EqualFold(w.GetName(), name) {
			return true
		}
	}
	return false
}

func (f *fakeWorkspaceService) ListWorkspaces(_ context.Context, req *connect.Request[phronv1.ListWorkspacesRequest]) (*connect.Response[phronv1.ListWorkspacesResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*phronv1.Workspace
	for _, w := range f.workspaces {
		if req.Msg.GetExternalRef() == "" || w.GetExternalRef() == req.Msg.GetExternalRef() {
			out = append(out, w)
		}
	}
	return connect.NewResponse(&phronv1.ListWorkspacesResponse{Workspaces: out}), nil
}

func (f *fakeWorkspaceService) CreateWorkspace(_ context.Context, req *connect.Request[phronv1.CreateWorkspaceRequest]) (*connect.Response[phronv1.CreateWorkspaceResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if prev, ok := f.byRequest[req.Msg.GetRequestId()]; ok {
		return connect.NewResponse(&phronv1.CreateWorkspaceResponse{Workspace: prev}), nil
	}
	if f.nameTaken(req.Msg.GetName(), "") {
		return nil, connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("a Workspace named %q exists", req.Msg.GetName()))
	}
	f.next++
	w := &phronv1.Workspace{
		Id:          fmt.Sprintf("ws-%d", f.next),
		Name:        req.Msg.GetName(),
		Slug:        strings.ToLower(strings.ReplaceAll(req.Msg.GetName(), " ", "-")),
		ExternalRef: req.Msg.GetExternalRef(),
		State:       phronv1.WorkspaceState_WORKSPACE_STATE_ACTIVE,
		CreatedAt:   timestamppb.Now(),
	}
	f.workspaces = append(f.workspaces, w)
	f.byRequest[req.Msg.GetRequestId()] = w
	return connect.NewResponse(&phronv1.CreateWorkspaceResponse{Workspace: w}), nil
}

func (f *fakeWorkspaceService) RenameWorkspace(_ context.Context, req *connect.Request[phronv1.RenameWorkspaceRequest]) (*connect.Response[phronv1.RenameWorkspaceResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w := f.find(req.Msg.GetWorkspaceId())
	if w == nil {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("no Workspace %q", req.Msg.GetWorkspaceId()))
	}
	if name := req.Msg.GetName(); name != "" {
		if f.nameTaken(name, w.GetId()) {
			return nil, connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("a Workspace named %q exists", name))
		}
		w.Name = name
	}
	if ref := req.Msg.ExternalRef; ref != nil {
		w.ExternalRef = *ref
	}
	return connect.NewResponse(&phronv1.RenameWorkspaceResponse{Workspace: w}), nil
}

func (f *fakeWorkspaceService) SetWorkspaceLimits(_ context.Context, req *connect.Request[phronv1.SetWorkspaceLimitsRequest]) (*connect.Response[phronv1.SetWorkspaceLimitsResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w := f.find(req.Msg.GetWorkspaceId())
	if w == nil {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("no Workspace %q", req.Msg.GetWorkspaceId()))
	}
	w.MaxServers = req.Msg.GetMaxServers()
	w.MaxVcpus = req.Msg.GetMaxVcpus()
	return connect.NewResponse(&phronv1.SetWorkspaceLimitsResponse{Workspace: w}), nil
}

func (f *fakeWorkspaceService) DeleteWorkspace(_ context.Context, req *connect.Request[phronv1.DeleteWorkspaceRequest]) (*connect.Response[phronv1.DeleteWorkspaceResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w := f.find(req.Msg.GetWorkspaceId())
	if w == nil {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("no Workspace %q", req.Msg.GetWorkspaceId()))
	}
	if w.GetIsDefault() {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("the default Workspace cannot be deleted"))
	}
	for i, x := range f.workspaces {
		if x == w {
			f.workspaces = append(f.workspaces[:i], f.workspaces[i+1:]...)
			break
		}
	}
	return connect.NewResponse(&phronv1.DeleteWorkspaceResponse{WorkspaceId: w.GetId()}), nil
}
