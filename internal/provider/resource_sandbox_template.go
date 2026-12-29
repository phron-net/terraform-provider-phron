package provider

import (
	"context"
	"fmt"
	"time"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/resourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

var (
	_ resource.Resource                     = (*sandboxTemplateResource)(nil)
	_ resource.ResourceWithConfigure        = (*sandboxTemplateResource)(nil)
	_ resource.ResourceWithImportState      = (*sandboxTemplateResource)(nil)
	_ resource.ResourceWithConfigValidators = (*sandboxTemplateResource)(nil)
)

// templateTimeout bounds the wait for a template version to be published: a build can take a while.
var templateTimeout = 30 * time.Minute

// maxDockerfileChars is the largest Dockerfile the API takes, 64 KiB.
const maxDockerfileChars = 64 << 10

// NewSandboxTemplateResource returns the phron_sandbox_template resource.
func NewSandboxTemplateResource() resource.Resource { return &sandboxTemplateResource{} }

type sandboxTemplateResource struct {
	clients *Clients
}

// sandboxTemplateModel is the phron_sandbox_template resource. Its settings are fixed by the API, so a change to one
// replaces the template. Its source (image, Dockerfile or repository) is published as a new version in place, and
// published_version is the number of the newest published version: a phron_sandbox that names it as its
// template_version moves to it.
type sandboxTemplateModel struct {
	ID               types.String `tfsdk:"id"`
	Name             types.String `tfsdk:"name"`
	WorkspaceID      types.String `tfsdk:"workspace_id"`
	Class            types.String `tfsdk:"class"`
	VCPUs            types.Int64  `tfsdk:"vcpus"`
	MemoryGiB        types.Int64  `tfsdk:"memory_gib"`
	DiskGiB          types.Int64  `tfsdk:"disk_gib"`
	IdleTimeoutSecs  types.Int64  `tfsdk:"idle_timeout_seconds"`
	EgressDefault    types.String `tfsdk:"egress_default"`
	Image            types.String `tfsdk:"image"`
	Dockerfile       types.String `tfsdk:"dockerfile"`
	RegistryUsername types.String `tfsdk:"registry_username"`
	RegistryPassword types.String `tfsdk:"registry_password"`
	PublishedVersion types.Int64  `tfsdk:"published_version"`
	FileSystems      types.Set    `tfsdk:"file_systems"`
	Repository       types.Object `tfsdk:"repository"`
	ReplaceOldest    types.Bool   `tfsdk:"replace_oldest_unused"`
	PrivateNetworks  types.Set    `tfsdk:"private_network_ids"`
}

// templateRepositoryModel is the `repository` attribute.
type templateRepositoryModel struct {
	URL              types.String `tfsdk:"url"`
	Ref              types.String `tfsdk:"ref"`
	DevcontainerPath types.String `tfsdk:"devcontainer_path"`
	Secret           types.String `tfsdk:"secret"`
}

var templateRepositoryTypes = map[string]attr.Type{
	"url":               types.StringType,
	"ref":               types.StringType,
	"devcontainer_path": types.StringType,
	"secret":            types.StringType,
}

func (r *sandboxTemplateResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_sandbox_template"
}

func (r *sandboxTemplateResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replaceString := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	replaceKeepString := []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplace()}
	replaceInt := []planmodifier.Int64{int64planmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		Description: "A Phron Sandbox Template: the image, Dockerfile or repository Sandboxes start from, with the class, size and idle timeout they start with. " +
			"Its settings are fixed at creation, so changing one replaces the template. Changing `image`, `dockerfile` or `repository` publishes a new version in place: " +
			"Sandboxes that run an older version are not changed, and `published_version` moves to the new number, which a `phron_sandbox` names as its `template_version` to move to it. " +
			"Creating or publishing waits until the version is published; a version that fails is an error.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The template id.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:      true,
				Description:   "The template's name, 1 to 63 characters, unique among the Workspace's own templates. Changing it replaces the template.",
				Validators:    []validator.String{stringvalidator.LengthBetween(1, 63)},
				PlanModifiers: replaceString,
			},
			"workspace_id": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Description:   "The Workspace that owns the template. Left out, it is the Organization's default Workspace. Changing it replaces the template.",
				PlanModifiers: replaceKeepString,
			},
			"class": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Default:       stringdefault.StaticString("code"),
				Description:   "`code` (a user-space kernel, the default) or `computer` (a Devbox, with its own kernel). A `repository` needs `computer`. Changing it replaces the template.",
				Validators:    []validator.String{stringvalidator.OneOf("code", "computer")},
				PlanModifiers: replaceString,
			},
			"vcpus": schema.Int64Attribute{
				Required:      true,
				Description:   "Virtual CPUs, whole cores, of the Sandboxes that start from the template. Changing it replaces the template.",
				Validators:    []validator.Int64{int64validator.AtLeast(1)},
				PlanModifiers: replaceInt,
			},
			"memory_gib": schema.Int64Attribute{
				Required:      true,
				Description:   "Memory in GiB of the Sandboxes that start from the template. Changing it replaces the template.",
				Validators:    []validator.Int64{int64validator.AtLeast(1)},
				PlanModifiers: replaceInt,
			},
			"disk_gib": schema.Int64Attribute{
				Optional:      true,
				Computed:      true,
				Description:   "Disk in GiB of the Sandboxes that start from the template, 2 to 40 for each vCPU; 4 when left out. Changing it replaces the template.",
				Validators:    []validator.Int64{int64validator.AtLeast(2)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown(), int64planmodifier.RequiresReplace()},
			},
			"idle_timeout_seconds": schema.Int64Attribute{
				Optional:      true,
				Computed:      true,
				Default:       int64default.StaticInt64(600),
				Description:   "Seconds without activity after which a Sandbox that starts from the template is paused; 600 (10 minutes) by default. Changing it replaces the template.",
				Validators:    []validator.Int64{int64validator.AtLeast(1)},
				PlanModifiers: replaceInt,
			},
			"egress_default": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Default:       stringdefault.StaticString("allow"),
				Description:   "`allow` (the default) or `deny`: what an outgoing connection of a Sandbox that starts from the template does when no rule of the Sandbox's own policy matches it. Changing it replaces the template.",
				Validators:    []validator.String{stringvalidator.OneOf("allow", "deny")},
				PlanModifiers: replaceString,
			},
			"file_systems": schema.SetNestedAttribute{
				Optional: true,
				Description: "Shared File Systems a Sandbox that starts from the template has, unless the Sandbox says otherwise, at most 4. " +
					"Each is a Shared File System of the template's Workspace. Changing it replaces the template.",
				Validators:    []validator.Set{setvalidator.SizeAtMost(maxFileSystems)},
				NestedObject:  schema.NestedAttributeObject{Attributes: fileSystemAttributes()},
				PlanModifiers: []planmodifier.Set{replaceWhenOtherFileSystems()},
			},
			"private_network_ids": schema.SetAttribute{
				ElementType: types.StringType,
				Optional:    true,
				Description: "Ids of the Private Networks a Sandbox that starts from the template is attached to, unless the Sandbox says otherwise, at most 4. " +
					"Each is a Private Network of the template's Workspace; a create in another Location than the network's is refused. A Sandbox made with a Phron API Key has them too. Changing it replaces the template.",
				Validators:    privateNetworkIDValidators(),
				PlanModifiers: []planmodifier.Set{replaceWhenOtherPrivateNetworks()},
			},
			"image": schema.StringAttribute{
				Optional:    true,
				Description: "The OCI image the template boots from, such as `ghcr.io/example/agent:1.4`. Set one of `image`, `dockerfile` and `repository`. Changing it publishes a new version in place.",
			},
			"dockerfile": schema.StringAttribute{
				Optional: true,
				Description: "The Dockerfile the image is built from, at most 64 KiB, with no build context: `COPY` and `ADD` of your files fail the build. " +
					"Set one of `image`, `dockerfile` and `repository`. Changing it publishes a new version in place. Use `file(\"Dockerfile\")` to read it from a file.",
				Validators: []validator.String{stringvalidator.LengthAtMost(maxDockerfileChars)},
			},
			"repository": schema.SingleNestedAttribute{
				Optional: true,
				Description: "A Git repository whose devcontainer.json is built into the image, for a template of class `computer`. The repository's files are part of the image. " +
					"Set one of `image`, `dockerfile` and `repository`. Changing it publishes a new version in place. " +
					"A new commit on a branch changes nothing here: name a commit in `ref` to publish it.",
				Attributes: map[string]schema.Attribute{
					"url": schema.StringAttribute{
						Required:    true,
						Description: "The `https://` clone URL of a repository on a public host, with no user, password, query or fragment.",
					},
					"ref": schema.StringAttribute{
						Optional:    true,
						Description: "A branch, a tag or a full commit hash. Left out, the repository's default branch.",
					},
					"devcontainer_path": schema.StringAttribute{
						Optional:    true,
						Description: "The devcontainer.json to build, relative to the repository's root. Left out, `.devcontainer/devcontainer.json`, else `.devcontainer.json`.",
					},
					"secret": schema.StringAttribute{
						Optional: true,
						Description: "For a private repository: the name of a Workspace Secret whose header gives read access to it, " +
							"with the repository's host among its domains. Left out for a public repository.",
					},
				},
			},
			"replace_oldest_unused": schema.BoolAttribute{
				Optional: true,
				Description: "What publishing does when the template already keeps 20 versions. Left out or false, the publish is refused. " +
					"True, the oldest version that nothing uses is removed first, and its stored image is no longer billed. " +
					"A version is in use while a Sandbox made from it exists or a template saved from such a Sandbox holds it, " +
					"and the newest published version is never removed. A change to it alone publishes nothing.",
			},
			"registry_username": schema.StringAttribute{
				Optional:    true,
				Description: "The user that pulls a private `image`. Set with `registry_password`. Not read back from the API: a change to it alone publishes nothing.",
			},
			"registry_password": schema.StringAttribute{
				Optional:    true,
				Sensitive:   true,
				Description: "The password that pulls a private `image`. Write-only at the API: it is kept in the state and never read back.",
			},
			"published_version": schema.Int64Attribute{
				Computed:    true,
				Description: "The number of the newest published version, which new Sandboxes start from. 1 for the first version.",
			},
		},
	}
}

func (r *sandboxTemplateResource) ConfigValidators(context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{
		resourcevalidator.ExactlyOneOf(path.MatchRoot("image"), path.MatchRoot("dockerfile"), path.MatchRoot("repository")),
		resourcevalidator.RequiredTogether(path.MatchRoot("registry_username"), path.MatchRoot("registry_password")),
		// The API takes pull credentials for an image only: a Dockerfile's base image is pulled without them.
		resourcevalidator.Conflicting(path.MatchRoot("registry_username"), path.MatchRoot("dockerfile")),
		resourcevalidator.Conflicting(path.MatchRoot("registry_password"), path.MatchRoot("dockerfile")),
		resourcevalidator.Conflicting(path.MatchRoot("registry_username"), path.MatchRoot("repository")),
		resourcevalidator.Conflicting(path.MatchRoot("registry_password"), path.MatchRoot("repository")),
	}
}

func (r *sandboxTemplateResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	configureResource(req, resp, &r.clients)
}

func templateClassProto(word string) phronv1.SandboxClass {
	if word == "computer" {
		return phronv1.SandboxClass_SANDBOX_CLASS_COMPUTER
	}
	return phronv1.SandboxClass_SANDBOX_CLASS_CODE
}

// templateSettings is the settings the model names, for a create.
func templateSettings(m *sandboxTemplateModel) *phronv1.SandboxTemplateSettings {
	idle := int32(m.IdleTimeoutSecs.ValueInt64())
	size := &phronv1.SandboxSize{Vcpus: int32(m.VCPUs.ValueInt64()), MemoryGib: int32(m.MemoryGiB.ValueInt64())}
	if !m.DiskGiB.IsNull() && !m.DiskGiB.IsUnknown() {
		v := int32(m.DiskGiB.ValueInt64())
		size.DiskGib = &v
	}
	return &phronv1.SandboxTemplateSettings{
		Name:                      m.Name.ValueString(),
		Class:                     templateClassProto(m.Class.ValueString()),
		DefaultSize:               size,
		DefaultIdleTimeoutSeconds: &idle,
		DefaultEgressPolicy:       &phronv1.SandboxEgressPolicy{DefaultAction: egressActionProto(m.EgressDefault.ValueString())},
	}
}

func egressActionProto(word string) phronv1.EgressAction {
	if word == "deny" {
		return phronv1.EgressAction_EGRESS_ACTION_DENY
	}
	return phronv1.EgressAction_EGRESS_ACTION_ALLOW
}

// egressDefaultWord is a template's default egress action; a template with no policy is open.
func egressDefaultWord(t *phronv1.SandboxTemplate) string {
	if t.GetDefaultEgressPolicy().GetDefaultAction() == phronv1.EgressAction_EGRESS_ACTION_DENY {
		return "deny"
	}
	return "allow"
}

// isDockerfile is true when the model's source is a Dockerfile rather than an image.
func isDockerfile(m *sandboxTemplateModel) bool {
	return !m.Dockerfile.IsNull() && !m.Dockerfile.IsUnknown()
}

// isRepository is true when the model's source is a repository.
func isRepository(m *sandboxTemplateModel) bool {
	return !m.Repository.IsNull() && !m.Repository.IsUnknown()
}

// repositorySource is the repository a model names.
func repositorySource(ctx context.Context, m *sandboxTemplateModel, diags *diag.Diagnostics) *phronv1.SandboxTemplateRepository {
	var r templateRepositoryModel
	diags.Append(m.Repository.As(ctx, &r, basetypes.ObjectAsOptions{})...)
	return &phronv1.SandboxTemplateRepository{
		Url:              r.URL.ValueString(),
		Ref:              r.Ref.ValueString(),
		DevcontainerPath: r.DevcontainerPath.ValueString(),
		Secret:           r.Secret.ValueString(),
	}
}

// readRepository is the `repository` of an imported template. The API reports the devcontainer.json that was built,
// asked for or not, so one of the two the API looks for by itself reads back as left out.
func readRepository(source *phronv1.SandboxTemplateRepositorySource) types.Object {
	optional := func(s string) types.String {
		if s == "" {
			return types.StringNull()
		}
		return types.StringValue(s)
	}
	devcontainer := source.GetDevcontainerPath()
	if devcontainer == ".devcontainer/devcontainer.json" || devcontainer == ".devcontainer.json" {
		devcontainer = ""
	}
	return types.ObjectValueMust(templateRepositoryTypes, map[string]attr.Value{
		"url":               types.StringValue(source.GetUrl()),
		"ref":               optional(source.GetRef()),
		"devcontainer_path": optional(devcontainer),
		"secret":            optional(source.GetSecret()),
	})
}

// imageSource is the image a model names, with its pull credentials when it has them.
func imageSource(m *sandboxTemplateModel) *phronv1.SandboxTemplateImage {
	img := &phronv1.SandboxTemplateImage{Image: m.Image.ValueString()}
	if !m.RegistryUsername.IsNull() && !m.RegistryUsername.IsUnknown() {
		img.Credentials = &phronv1.RegistryCredentials{Username: m.RegistryUsername.ValueString(), Password: m.RegistryPassword.ValueString()}
	}
	return img
}

// applyTemplate copies what the API reports into the model. The source fields are the configuration's, not the API's,
// so they are left as they are.
func applyTemplate(m *sandboxTemplateModel, t *phronv1.SandboxTemplate) {
	m.ID = types.StringValue(t.GetId())
	m.Name = types.StringValue(t.GetName())
	m.WorkspaceID = types.StringValue(t.GetWorkspaceId())
	m.Class = types.StringValue(enumWord("SANDBOX_CLASS_", t.GetClass().String()))
	m.VCPUs = types.Int64Value(int64(t.GetDefaultSize().GetVcpus()))
	m.MemoryGiB = types.Int64Value(int64(t.GetDefaultSize().GetMemoryGib()))
	m.DiskGiB = types.Int64Value(int64(t.GetDefaultSize().GetDiskGib()))
	m.IdleTimeoutSecs = types.Int64Value(int64(t.GetDefaultIdleTimeoutSeconds()))
	m.EgressDefault = types.StringValue(egressDefaultWord(t))
	m.PublishedVersion = types.Int64Value(int64(t.GetPublishedVersion()))
	// A template with none keeps what the configuration says: nothing, or an empty set.
	if len(t.GetFileSystems()) > 0 || !m.FileSystems.IsNull() {
		var diags diag.Diagnostics
		if set := fileSystemsValue(context.Background(), m.FileSystems, t.GetFileSystems(), &diags); !diags.HasError() {
			m.FileSystems = set
		}
	}
	if len(t.GetPrivateNetworkIds()) > 0 || !m.PrivateNetworks.IsNull() {
		m.PrivateNetworks = stringSet(t.GetPrivateNetworkIds())
	}
}

// templateVersionPage is one page of a template's versions, newest first.
func templateVersionPage(ctx context.Context, c *Clients, templateID, token string) (*phronv1.ListSandboxTemplateVersionsResponse, error) {
	res, err := c.Sandbox.ListSandboxTemplateVersions(ctx, connect.NewRequest(&phronv1.ListSandboxTemplateVersionsRequest{
		TemplateId: templateID, PageSize: 50, PageToken: token,
	}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

// getTemplateVersion reads one version by id. The newest versions come first, so a version just published is on the
// first page.
func getTemplateVersion(ctx context.Context, c *Clients, templateID, versionID string) (*phronv1.SandboxTemplateVersion, error) {
	page, err := templateVersionPage(ctx, c, templateID, "")
	if err != nil {
		return nil, err
	}
	for _, v := range page.GetVersions() {
		if v.GetId() == versionID {
			return v, nil
		}
	}
	return nil, errNotFound("the template version")
}

// templateVersionByNumber reads the version with a number, through the pages, and is nil when there is none.
func templateVersionByNumber(ctx context.Context, c *Clients, templateID string, number int32) (*phronv1.SandboxTemplateVersion, error) {
	token := ""
	for {
		page, err := templateVersionPage(ctx, c, templateID, token)
		if err != nil {
			return nil, err
		}
		for _, v := range page.GetVersions() {
			if v.GetNumber() == number {
				return v, nil
			}
		}
		token = page.GetNextPageToken()
		if token == "" {
			return nil, nil
		}
	}
}

// waitVersionPublished polls the version until it is PUBLISHED, which is when Sandboxes can start from it. A version
// that ends FAILED is an error that carries the API's reason.
func (r *sandboxTemplateResource) waitVersionPublished(ctx context.Context, templateID, versionID string) (*phronv1.SandboxTemplateVersion, error) {
	return awaitState(ctx, "the template version to be published", templateTimeout,
		func(ctx context.Context) (*phronv1.SandboxTemplateVersion, error) {
			return getTemplateVersion(ctx, r.clients, templateID, versionID)
		},
		func(v *phronv1.SandboxTemplateVersion) (bool, error) {
			switch v.GetState() {
			case phronv1.SandboxTemplateVersionState_SANDBOX_TEMPLATE_VERSION_STATE_PUBLISHED:
				return true, nil
			case phronv1.SandboxTemplateVersionState_SANDBOX_TEMPLATE_VERSION_STATE_FAILED:
				return false, fmt.Errorf("version %d of the template failed: %s", v.GetNumber(), v.GetFailureMessage())
			}
			return false, nil
		})
}

func (r *sandboxTemplateResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m sandboxTemplateModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	requestID, err := newRequestID()
	if err != nil {
		addErr(&resp.Diagnostics, "Creating the Sandbox Template failed", err)
		return
	}
	settings := templateSettings(&m)
	settings.FileSystems = fileSystemsProto(ctx, m.FileSystems, &resp.Diagnostics)
	settings.PrivateNetworkIds = privateNetworkIDs(ctx, m.PrivateNetworks, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	var (
		tpl *phronv1.SandboxTemplate
		ver *phronv1.SandboxTemplateVersion
	)
	if isDockerfile(&m) {
		body := &phronv1.BuildSandboxTemplateRequest{
			Settings:    settings,
			Dockerfile:  &phronv1.SandboxTemplateDockerfile{Dockerfile: m.Dockerfile.ValueString()},
			WorkspaceId: m.WorkspaceID.ValueString(),
			RequestId:   requestID,
		}
		err = retryUnavailable(ctx, func() error {
			res, err := r.clients.Sandbox.BuildSandboxTemplate(ctx, connect.NewRequest(body))
			if err == nil {
				tpl, ver = res.Msg.GetTemplate(), res.Msg.GetVersion()
			}
			return err
		})
	} else {
		body := &phronv1.CreateSandboxTemplateRequest{
			Settings:    settings,
			WorkspaceId: m.WorkspaceID.ValueString(),
			RequestId:   requestID,
		}
		if isRepository(&m) {
			body.Repository = repositorySource(ctx, &m, &resp.Diagnostics)
			if resp.Diagnostics.HasError() {
				return
			}
		} else {
			body.Image = imageSource(&m)
		}
		err = retryUnavailable(ctx, func() error {
			res, err := r.clients.Sandbox.CreateSandboxTemplate(ctx, connect.NewRequest(body))
			if err == nil {
				tpl, ver = res.Msg.GetTemplate(), res.Msg.GetVersion()
			}
			return err
		})
	}
	if err != nil {
		addErr(&resp.Diagnostics, "Creating the Sandbox Template failed", err)
		return
	}
	// The id is in state from here on: a version that fails leaves the template tainted, not orphaned.
	applyTemplate(&m, tpl)
	if _, err := r.waitVersionPublished(ctx, tpl.GetId(), ver.GetId()); err != nil {
		addErr(&resp.Diagnostics, "Waiting for the Sandbox Template's version to be published failed", err)
		saveState(ctx, &resp.State, &m, &resp.Diagnostics)
		return
	}
	if gone, err := r.doRead(ctx, &m); err != nil || gone {
		if err == nil {
			err = errNotFound("the Sandbox Template")
		}
		addErr(&resp.Diagnostics, "Reading the Sandbox Template after its version was published failed", err)
	}
	saveState(ctx, &resp.State, &m, &resp.Diagnostics)
}

// doRead refreshes the model from the API; gone is true when the template does not exist or is deleted. An imported
// template has no source in its state: the repository its newest version was built from, or the image it booted from,
// is read back as the source, and a Dockerfile build has none to read back.
func (r *sandboxTemplateResource) doRead(ctx context.Context, m *sandboxTemplateModel) (gone bool, err error) {
	res, err := r.clients.Sandbox.GetSandboxTemplate(ctx, connect.NewRequest(&phronv1.GetSandboxTemplateRequest{TemplateId: m.ID.ValueString()}))
	if isNotFound(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	t := res.Msg.GetTemplate()
	if t.GetDeletedAt() != nil {
		return true, nil
	}
	applyTemplate(m, t)
	if m.Image.IsNull() && m.Dockerfile.IsNull() && m.Repository.IsNull() && t.GetPublishedVersion() > 0 {
		v, err := templateVersionByNumber(ctx, r.clients, t.GetId(), t.GetPublishedVersion())
		if err != nil {
			return false, err
		}
		switch {
		case v.GetRepository() != nil:
			m.Repository = readRepository(v.GetRepository())
		case v.GetBuildId() == "" && v.GetImage() != "":
			m.Image = types.StringValue(v.GetImage())
		}
	}
	return false, nil
}

func (r *sandboxTemplateResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m sandboxTemplateModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	gone, err := r.doRead(ctx, &m)
	if err != nil {
		addErr(&resp.Diagnostics, "Reading the Sandbox Template failed", err)
		return
	}
	if gone {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Update publishes a version when the source changed, waits until it is published, and reads the template back. A
// change to the registry username or password alone publishes nothing: the state takes the new value.
func (r *sandboxTemplateResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior sandboxTemplateModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.ID = prior.ID
	templateID := prior.ID.ValueString()
	if !plan.Image.Equal(prior.Image) || !plan.Dockerfile.Equal(prior.Dockerfile) || !plan.Repository.Equal(prior.Repository) {
		requestID, err := newRequestID()
		if err != nil {
			addErr(&resp.Diagnostics, "Publishing a version of the Sandbox Template failed", err)
			saveAfterFailedUpdate(ctx, &resp.State, prior, refreshWith(r.doRead), &resp.Diagnostics)
			return
		}
		body := &phronv1.PublishSandboxTemplateVersionRequest{TemplateId: templateID, RequestId: requestID, ReplaceOldestUnused: plan.ReplaceOldest.ValueBool()}
		if isRepository(&plan) {
			repository := repositorySource(ctx, &plan, &resp.Diagnostics)
			if resp.Diagnostics.HasError() {
				return
			}
			body.Source = &phronv1.PublishSandboxTemplateVersionRequest_Repository{Repository: repository}
		} else if isDockerfile(&plan) {
			body.Source = &phronv1.PublishSandboxTemplateVersionRequest_Dockerfile{Dockerfile: &phronv1.SandboxTemplateDockerfile{Dockerfile: plan.Dockerfile.ValueString()}}
		} else {
			body.Source = &phronv1.PublishSandboxTemplateVersionRequest_Image{Image: imageSource(&plan)}
		}
		var ver *phronv1.SandboxTemplateVersion
		err = retryUnavailable(ctx, func() error {
			res, err := r.clients.Sandbox.PublishSandboxTemplateVersion(ctx, connect.NewRequest(body))
			if err == nil {
				ver = res.Msg.GetVersion()
			}
			return err
		})
		if err != nil {
			addErr(&resp.Diagnostics, "Publishing a version of the Sandbox Template failed", err)
			saveAfterFailedUpdate(ctx, &resp.State, prior, refreshWith(r.doRead), &resp.Diagnostics)
			return
		}
		// The state keeps the prior source until the version is published, so a failed version is published again by
		// the next apply.
		if _, err := r.waitVersionPublished(ctx, templateID, ver.GetId()); err != nil {
			addErr(&resp.Diagnostics, "Waiting for the Sandbox Template's new version to be published failed", err)
			saveAfterFailedUpdate(ctx, &resp.State, prior, refreshWith(r.doRead), &resp.Diagnostics)
			return
		}
	}
	gone, err := r.doRead(ctx, &plan)
	if err == nil && gone {
		err = errNotFound("the Sandbox Template")
	}
	if err != nil {
		addErr(&resp.Diagnostics, "Reading the Sandbox Template after the update failed", err)
	}
	saveState(ctx, &resp.State, &plan, &resp.Diagnostics)
}

// Delete deletes the template. No Sandbox can start from it afterwards; the Sandboxes that run from it are not changed.
// A template already deleted is gone.
func (r *sandboxTemplateResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m sandboxTemplateModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := retryUnavailable(ctx, func() error {
		_, err := r.clients.Sandbox.DeleteSandboxTemplate(ctx, connect.NewRequest(&phronv1.DeleteSandboxTemplateRequest{TemplateId: m.ID.ValueString()}))
		return err
	})
	if err != nil && !isNotFound(err) {
		addErr(&resp.Diagnostics, "Deleting the Sandbox Template failed", err)
	}
}

func (r *sandboxTemplateResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
