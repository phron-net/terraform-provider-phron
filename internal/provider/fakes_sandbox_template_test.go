package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

// The template half of fakeSandboxService. A version is BOOTING (an image) or BUILDING (a Dockerfile) when it is made.
// Each read of a template's versions answers the state the version has and then moves it one step on: a BOOTING or
// BUILDING version is PUBLISHED on the next read, or FAILED when its image contains "broken". A deleted template keeps
// its record with deleted_at set, and deleting it again changes nothing.

func (f *fakeSandboxService) CreateSandboxTemplate(_ context.Context, req *connect.Request[phronv1.CreateSandboxTemplateRequest]) (*connect.Response[phronv1.CreateSandboxTemplateResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := req.Msg
	tpl, v, err := f.makeTemplate(m.GetRequestId(), m.GetSettings(), m.GetWorkspaceId(), m.GetImage().GetImage(), "")
	if err != nil {
		return nil, err
	}
	setRepository(v, m.GetRepository())
	return connect.NewResponse(&phronv1.CreateSandboxTemplateResponse{Template: proto.Clone(tpl).(*phronv1.SandboxTemplate), Version: proto.Clone(v).(*phronv1.SandboxTemplateVersion)}), nil
}

func (f *fakeSandboxService) BuildSandboxTemplate(_ context.Context, req *connect.Request[phronv1.BuildSandboxTemplateRequest]) (*connect.Response[phronv1.BuildSandboxTemplateResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := req.Msg
	tpl, v, err := f.makeTemplate(m.GetRequestId(), m.GetSettings(), m.GetWorkspaceId(), "", m.GetDockerfile().GetDockerfile())
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&phronv1.BuildSandboxTemplateResponse{Template: proto.Clone(tpl).(*phronv1.SandboxTemplate), Version: proto.Clone(v).(*phronv1.SandboxTemplateVersion)}), nil
}

// makeTemplate adds a template and its first version. A repeat of the request answers the same template's first
// version. A name a live template of the Workspace already has is ALREADY_EXISTS.
func (f *fakeSandboxService) makeTemplate(requestID string, s *phronv1.SandboxTemplateSettings, workspace, image, dockerfile string) (*phronv1.SandboxTemplate, *phronv1.SandboxTemplateVersion, error) {
	if workspace == "" {
		workspace = "ws-default"
	}
	if id, ok := f.templateByReq[requestID]; ok {
		return f.templates[id], f.versions[id][0], nil
	}
	for _, t := range f.templates {
		if t.GetName() == s.GetName() && t.GetWorkspaceId() == workspace && t.GetDeletedAt() == nil {
			return nil, nil, connect.NewError(connect.CodeAlreadyExists, errors.New("a template with that name exists in the Workspace"))
		}
	}
	f.nextTemplate++
	id := fmt.Sprintf("tpl-%d", f.nextTemplate)
	idle := int32(600)
	if s.DefaultIdleTimeoutSeconds != nil {
		idle = s.GetDefaultIdleTimeoutSeconds()
	}
	tpl := &phronv1.SandboxTemplate{
		Id: id, Name: s.GetName(), Visibility: phronv1.SandboxTemplateVisibility_SANDBOX_TEMPLATE_VISIBILITY_WORKSPACE,
		WorkspaceId: workspace, Class: s.GetClass(),
		DefaultSize: proto.Clone(s.GetDefaultSize()).(*phronv1.SandboxSize), DefaultIdleTimeoutSeconds: idle,
		DefaultEgressPolicy: s.GetDefaultEgressPolicy(),
		FileSystems:         s.GetFileSystems(),
		PrivateNetworkIds:   s.GetPrivateNetworkIds(),
		CreatedAt:           timestamppb.Now(),
	}
	if tpl.DefaultSize.DiskGib == nil {
		disk := int32(4)
		tpl.DefaultSize.DiskGib = &disk
	}
	f.templates[id] = tpl
	f.templateByReq[requestID] = id
	v := f.addVersion(id, image, dockerfile)
	return tpl, v, nil
}

// addVersion appends the next version of a template: BUILDING for a Dockerfile, BOOTING for an image.
func (f *fakeSandboxService) addVersion(templateID, image, dockerfile string) *phronv1.SandboxTemplateVersion {
	f.nextVersion++
	v := &phronv1.SandboxTemplateVersion{
		Id: fmt.Sprintf("ver-%d", f.nextVersion), Number: int32(len(f.versions[templateID]) + 1), Image: image,
		State: phronv1.SandboxTemplateVersionState_SANDBOX_TEMPLATE_VERSION_STATE_BOOTING, CreatedAt: timestamppb.Now(),
	}
	if dockerfile != "" {
		v.State = phronv1.SandboxTemplateVersionState_SANDBOX_TEMPLATE_VERSION_STATE_BUILDING
		v.BuildId = fmt.Sprintf("build-%d", f.nextVersion)
	}
	f.versions[templateID] = append(f.versions[templateID], v)
	return v
}

func (f *fakeSandboxService) PublishSandboxTemplateVersion(_ context.Context, req *connect.Request[phronv1.PublishSandboxTemplateVersionRequest]) (*connect.Response[phronv1.PublishSandboxTemplateVersionResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := req.Msg
	t, ok := f.templates[m.GetTemplateId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no such template"))
	}
	if t.GetDeletedAt() != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("the template is deleted"))
	}
	image, dockerfile := "", ""
	if img := m.GetImage(); img != nil {
		image = img.GetImage()
	} else if m.GetRepository() == nil {
		dockerfile = m.GetDockerfile().GetDockerfile()
	}
	v := f.addVersion(t.GetId(), image, dockerfile)
	setRepository(v, m.GetRepository())
	f.replacedOldest = append(f.replacedOldest, m.GetReplaceOldestUnused())
	return connect.NewResponse(&phronv1.PublishSandboxTemplateVersionResponse{Version: proto.Clone(v).(*phronv1.SandboxTemplateVersion)}), nil
}

// setRepository records on a version the repository it was asked from, with the devcontainer.json the platform found.
func setRepository(v *phronv1.SandboxTemplateVersion, r *phronv1.SandboxTemplateRepository) {
	if r == nil {
		return
	}
	devcontainer := r.GetDevcontainerPath()
	if devcontainer == "" {
		devcontainer = ".devcontainer/devcontainer.json"
	}
	v.Image = "registry.example/built:1"
	v.Repository = &phronv1.SandboxTemplateRepositorySource{Url: r.GetUrl(), Ref: r.GetRef(), DevcontainerPath: devcontainer, Secret: r.GetSecret()}
}

// advanceVersion moves a version one step on, as the platform does between two reads.
func advanceVersion(v *phronv1.SandboxTemplateVersion) {
	if v.GetState() != phronv1.SandboxTemplateVersionState_SANDBOX_TEMPLATE_VERSION_STATE_BOOTING &&
		v.GetState() != phronv1.SandboxTemplateVersionState_SANDBOX_TEMPLATE_VERSION_STATE_BUILDING {
		return
	}
	if strings.Contains(v.GetImage(), "broken") {
		v.State = phronv1.SandboxTemplateVersionState_SANDBOX_TEMPLATE_VERSION_STATE_FAILED
		v.FailureMessage = "the image cannot be pulled: not found"
		return
	}
	v.State = phronv1.SandboxTemplateVersionState_SANDBOX_TEMPLATE_VERSION_STATE_PUBLISHED
	v.ImageDigest = "sha256:fake"
	v.PublishedAt = timestamppb.Now()
}

// publishedVersion is the number of the newest PUBLISHED version, 0 while none is published.
func publishedVersion(versions []*phronv1.SandboxTemplateVersion) int32 {
	var newest int32
	for _, v := range versions {
		if v.GetState() == phronv1.SandboxTemplateVersionState_SANDBOX_TEMPLATE_VERSION_STATE_PUBLISHED && v.GetNumber() > newest {
			newest = v.GetNumber()
		}
	}
	return newest
}

func (f *fakeSandboxService) GetSandboxTemplate(_ context.Context, req *connect.Request[phronv1.GetSandboxTemplateRequest]) (*connect.Response[phronv1.GetSandboxTemplateResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.templates[req.Msg.GetTemplateId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no such template"))
	}
	out := proto.Clone(t).(*phronv1.SandboxTemplate)
	out.PublishedVersion = publishedVersion(f.versions[t.GetId()])
	return connect.NewResponse(&phronv1.GetSandboxTemplateResponse{Template: out}), nil
}

// ListSandboxTemplateVersions answers the versions newest first, each in the state it has, then moves them on.
func (f *fakeSandboxService) ListSandboxTemplateVersions(_ context.Context, req *connect.Request[phronv1.ListSandboxTemplateVersionsRequest]) (*connect.Response[phronv1.ListSandboxTemplateVersionsResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	versions := f.versions[req.Msg.GetTemplateId()]
	if _, ok := f.templates[req.Msg.GetTemplateId()]; !ok {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no such template"))
	}
	var out []*phronv1.SandboxTemplateVersion
	for i := len(versions) - 1; i >= 0; i-- {
		out = append(out, proto.Clone(versions[i]).(*phronv1.SandboxTemplateVersion))
	}
	for _, v := range versions {
		advanceVersion(v)
	}
	return connect.NewResponse(&phronv1.ListSandboxTemplateVersionsResponse{Versions: out}), nil
}

// ListSandboxTemplates lists the Workspace's live templates; the fake keeps no ready templates.
func (f *fakeSandboxService) ListSandboxTemplates(_ context.Context, req *connect.Request[phronv1.ListSandboxTemplatesRequest]) (*connect.Response[phronv1.ListSandboxTemplatesResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*phronv1.SandboxTemplate
	for _, t := range f.templates {
		if t.GetDeletedAt() == nil || req.Msg.GetIncludeDeleted() {
			out = append(out, proto.Clone(t).(*phronv1.SandboxTemplate))
		}
	}
	return connect.NewResponse(&phronv1.ListSandboxTemplatesResponse{Templates: out}), nil
}

func (f *fakeSandboxService) DeleteSandboxTemplate(_ context.Context, req *connect.Request[phronv1.DeleteSandboxTemplateRequest]) (*connect.Response[phronv1.DeleteSandboxTemplateResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.templates[req.Msg.GetTemplateId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no such template"))
	}
	if t.GetDeletedAt() == nil {
		t.DeletedAt = timestamppb.Now()
	}
	return connect.NewResponse(&phronv1.DeleteSandboxTemplateResponse{Template: proto.Clone(t).(*phronv1.SandboxTemplate)}), nil
}

// liveTemplates is the number of templates that are not deleted.
func (f *fakeSandboxService) liveTemplates() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, t := range f.templates {
		if t.GetDeletedAt() == nil {
			n++
		}
	}
	return n
}
