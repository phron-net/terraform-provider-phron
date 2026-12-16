package provider

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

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

	// The cost reads: the months' Workspace lines and totals, each Workspace's day lines by id, the instant the month is
	// rated through, and pageCap, the most Workspaces a ListWorkspaceCosts page holds (0 for the requested size).
	monthCosts    map[string][]*phronv1.WorkspaceMonthCost
	monthTotals   map[string][]*phronv1.OrganizationCostTotal
	monthComplete bool
	ratedThrough  time.Time
	dayLines      map[string][]*phronv1.WorkspaceCostLine
	newestMissing bool
	pageCap       int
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

// setState sets the Workspace's state and answers the Workspace; an unknown id is NOT_FOUND.
func (f *fakeWorkspaceService) setState(id string, state phronv1.WorkspaceState) (*phronv1.Workspace, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w := f.find(id)
	if w == nil {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("no Workspace %q", id))
	}
	w.State = state
	return w, nil
}

func (f *fakeWorkspaceService) SuspendWorkspace(_ context.Context, req *connect.Request[phronv1.SuspendWorkspaceRequest]) (*connect.Response[phronv1.SuspendWorkspaceResponse], error) {
	w, err := f.setState(req.Msg.GetWorkspaceId(), phronv1.WorkspaceState_WORKSPACE_STATE_SUSPENDED)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&phronv1.SuspendWorkspaceResponse{Workspace: w}), nil
}

func (f *fakeWorkspaceService) ResumeWorkspace(_ context.Context, req *connect.Request[phronv1.ResumeWorkspaceRequest]) (*connect.Response[phronv1.ResumeWorkspaceResponse], error) {
	w, err := f.setState(req.Msg.GetWorkspaceId(), phronv1.WorkspaceState_WORKSPACE_STATE_ACTIVE)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&phronv1.ResumeWorkspaceResponse{Workspace: w}), nil
}

// GetWorkspaceCost answers the Workspace's day lines whose date is in the range, both included.
func (f *fakeWorkspaceService) GetWorkspaceCost(_ context.Context, req *connect.Request[phronv1.GetWorkspaceCostRequest]) (*connect.Response[phronv1.GetWorkspaceCostResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := req.Msg.GetWorkspaceId()
	if f.find(id) == nil {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("no Workspace %q", id))
	}
	var lines []*phronv1.WorkspaceCostLine
	for _, l := range f.dayLines[id] {
		if l.GetDate() >= req.Msg.GetFromDate() && l.GetDate() <= req.Msg.GetToDate() {
			lines = append(lines, l)
		}
	}
	return connect.NewResponse(&phronv1.GetWorkspaceCostResponse{
		WorkspaceId:        id,
		FromDate:           req.Msg.GetFromDate(),
		ToDate:             req.Msg.GetToDate(),
		Lines:              lines,
		NewestUsageMissing: f.newestMissing,
	}), nil
}

// ListWorkspaceCosts answers one page of the month's lines. The page holds the requested size (100 when 0), at most
// pageCap; the token is the index of the next line, as a string.
func (f *fakeWorkspaceService) ListWorkspaceCosts(_ context.Context, req *connect.Request[phronv1.ListWorkspaceCostsRequest]) (*connect.Response[phronv1.ListWorkspaceCostsResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	month := req.Msg.GetMonth()
	size := int(req.Msg.GetPageSize())
	if size == 0 {
		size = 100
	}
	if f.pageCap > 0 && size > f.pageCap {
		size = f.pageCap
	}
	start := 0
	if tok := req.Msg.GetPageToken(); tok != "" {
		n, err := strconv.Atoi(tok)
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("a page_token not from this call"))
		}
		start = n
	}
	all := f.monthCosts[month]
	if start > len(all) {
		start = len(all)
	}
	end := start + size
	res := &phronv1.ListWorkspaceCostsResponse{
		Month:         month,
		RatedThrough:  timestamppb.New(f.ratedThrough),
		MonthComplete: f.monthComplete,
		Totals:        f.monthTotals[month],
	}
	if end < len(all) {
		res.NextPageToken = strconv.Itoa(end)
	} else {
		end = len(all)
	}
	res.Workspaces = all[start:end]
	return connect.NewResponse(res), nil
}
