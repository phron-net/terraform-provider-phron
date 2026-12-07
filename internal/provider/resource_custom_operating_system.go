package provider

import (
	"context"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

var (
	_ resource.Resource                   = (*customOSResource)(nil)
	_ resource.ResourceWithConfigure      = (*customOSResource)(nil)
	_ resource.ResourceWithImportState    = (*customOSResource)(nil)
	_ resource.ResourceWithValidateConfig = (*customOSResource)(nil)
)

// NewCustomOperatingSystemResource returns the phron_custom_operating_system resource.
func NewCustomOperatingSystemResource() resource.Resource { return &customOSResource{} }

type customOSResource struct {
	clients *Clients
}

type customOSModel struct {
	ID               types.String `tfsdk:"id"`
	Name             types.String `tfsdk:"name"`
	Description      types.String `tfsdk:"description"`
	WorkspaceID      types.String `tfsdk:"workspace_id"`
	Location         types.String `tfsdk:"location"`
	Kind             types.String `tfsdk:"kind"`
	Firmware         types.String `tfsdk:"firmware"`
	TPM              types.Bool   `tfsdk:"tpm"`
	CloudInit        types.Bool   `tfsdk:"cloud_init"`
	LoginUser        types.String `tfsdk:"login_user"`
	DiskBackup       types.Object `tfsdk:"disk_backup"`
	BucketObject     types.Object `tfsdk:"bucket_object"`
	URL              types.Object `tfsdk:"url"`
	SourceCustomOSID types.String `tfsdk:"source_custom_operating_system_id"`
	State            types.String `tfsdk:"state"`
	FailureReason    types.String `tfsdk:"failure_reason"`
	SizeBytes        types.Int64  `tfsdk:"size_bytes"`
	MinDiskGiB       types.Int64  `tfsdk:"min_disk_gib"`
	CreatedAt        types.String `tfsdk:"created_at"`
	Timeouts         types.Object `tfsdk:"timeouts"`
}

type cosDiskBackupModel struct {
	ServerID     types.String `tfsdk:"server_id"`
	DiskBackupID types.String `tfsdk:"disk_backup_id"`
}

type cosURLModel struct {
	HTTPSURL types.String `tfsdk:"https_url"`
	SHA256   types.String `tfsdk:"sha256"`
}

type cosBucketModel struct {
	Bucket    types.String `tfsdk:"bucket"`
	ObjectKey types.String `tfsdk:"object_key"`
}

var (
	cosDiskBackupAttrTypes = map[string]attr.Type{"server_id": types.StringType, "disk_backup_id": types.StringType}
	cosBucketAttrTypes     = map[string]attr.Type{"bucket": types.StringType, "object_key": types.StringType}
	cosURLAttrTypes        = map[string]attr.Type{"https_url": types.StringType, "sha256": types.StringType}
	timeoutsAttrTypes      = map[string]attr.Type{"create": types.StringType}
)

// customOSCreateTimeout is how long a create waits for the import to finish.
var customOSCreateTimeout = 30 * time.Minute

func (r *customOSResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_custom_operating_system"
}

func (r *customOSResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		Description: "A Custom Operating System: either a bootable disk (kind \"disk\", the default) saved from an on-demand disk backup, an object in one of your own Object Storage buckets, or another Custom Operating System, that Servers of its Workspace can be created from (`custom_operating_system_id` of phron_server); or an installer image (kind \"install_media\", an ISO 9660 file of at most 20 GiB in one of your own buckets) that a Server boots from to install a system onto its own empty disk (`install_media_ids` of phron_server). " +
			"It is billed by its stored GiB for as long as it exists, from the moment the import is accepted. Creating it waits until it is ready; deleting it deletes the disk for good (Servers already created from it keep their own disks).",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The Custom Operating System id.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:    true,
				Description: "The name, 1 to 63 characters. Changed in place.",
			},
			"description": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
				Description: "A description. Changed in place.",
			},
			"workspace_id": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "The Workspace it belongs to for good. Leave it out for the Organization's default Workspace (an empty value is refused). Changing it replaces the resource.",
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplace(),
				},
			},
			"location": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "The Location id it is stored in; a Server created from it lives there. Empty means the source's Location (a bucket object needs one; a disk backup cannot be saved to another Location: copy a Custom Operating System instead). Changing it replaces the resource.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplace(),
				},
			},
			"kind": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Description:   "What it holds: \"disk\" (the default) or \"install_media\". An installer image comes from `bucket_object` or `url` (an ISO) or `source_custom_operating_system_id` (a copy of another installer image, which keeps its kind); a disk backup is not a source, and cloud_init and login_user do not apply to it. Changing it replaces the resource.",
				Validators:    []validator.String{stringvalidator.OneOf("disk", "install_media")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplace()},
			},
			"firmware": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Description:   "The firmware a Server created from it boots with: \"bios\" (the default), \"uefi\" (Secure Boot off) or \"uefi_secure\" (Secure Boot on). A system installed for UEFI, Windows 11 for one, needs a UEFI value. Changed in place; Servers already created are not affected. Not for a copy (source_custom_operating_system_id), which takes its source's.",
				Validators:    []validator.String{stringvalidator.OneOf("bios", "uefi", "uefi_secure")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"tpm": schema.BoolAttribute{
				Optional:      true,
				Computed:      true,
				Description:   "Whether a Server created from it has a virtual TPM 2.0, whose state is kept across stops, starts and moves (Windows 11 needs one). Defaults to false. Changed in place; Servers already created are not affected. Not for a copy, which takes its source's.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"cloud_init": schema.BoolAttribute{
				Optional:      true,
				Computed:      true,
				Description:   "Whether the system runs cloud-init, so the platform's first-boot part (SSH keys, hostname, guest agent) is joined with the Server's user_data. Without it a Server boots the disk as it is, with no SSH key installed, and gets its user_data exactly as given and its network settings in the NoCloud format, for the system to apply itself (Talos does). Defaults to false, except for a copy of another Custom Operating System (source_custom_operating_system_id), which inherits it from its source and ignores a value set here. Changed in place.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"login_user": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				Description:   "The system's default user, required when cloud_init is true (at most 32 characters: lowercase letters, digits, hyphens and underscores). A copy of another Custom Operating System (source_custom_operating_system_id) inherits it from its source and ignores a value set here. Changed in place.",
			},
			"disk_backup": schema.SingleNestedAttribute{
				Optional:    true,
				Description: "Source: an on-demand disk backup of a Server of your Organization. Exactly one of disk_backup, bucket_object, url and source_custom_operating_system_id is required. Changing it replaces the resource.",
				Attributes: map[string]schema.Attribute{
					"server_id":      schema.StringAttribute{Required: true, Description: "The Server the disk backup was taken of (it may be deleted while its disk backups are still kept)."},
					"disk_backup_id": schema.StringAttribute{Required: true, Description: "The id of a READY on-demand disk backup of that Server."},
				},
				PlanModifiers: []planmodifier.Object{objectplanmodifier.RequiresReplace()},
			},
			"bucket_object": schema.SingleNestedAttribute{
				Optional:    true,
				Description: "Source: a raw or qcow2 disk image (not an ISO or an archive) in one of your own Object Storage buckets; you need read access to the bucket. Changing it replaces the resource.",
				Attributes: map[string]schema.Attribute{
					"bucket":     schema.StringAttribute{Required: true, Description: "The bucket's name."},
					"object_key": schema.StringAttribute{Required: true, Description: "The object's key in that bucket."},
				},
				PlanModifiers: []planmodifier.Object{objectplanmodifier.RequiresReplace()},
			},
			"url": schema.SingleNestedAttribute{
				Optional:    true,
				Description: "Source: a file the platform downloads from the internet: a raw or qcow2 disk image, or (kind \"install_media\") an ISO. It has the same limits as an object in a bucket. A host that has only an IPv4 address is reached through a public gateway, which can be slow. Changing it replaces the resource.",
				Attributes: map[string]schema.Attribute{
					"https_url": schema.StringAttribute{
						Required:    true,
						Description: "The address of the file: an https URL of at most 2048 characters, with no user name or password in it (a private file belongs in a bucket), on a public host name or a global IPv6 address, port 443. Redirects are followed to https only. A query string, such as a signed URL's token, is used for the download and is never read back: the state keeps what you wrote.",
					},
					"sha256": schema.StringAttribute{
						Optional:    true,
						Description: "The SHA-256 of the file as the address serves it, as 64 hexadecimal characters (`sha256sum` prints it). The import fails when the file's SHA-256 differs.",
					},
				},
				PlanModifiers: []planmodifier.Object{objectplanmodifier.RequiresReplace()},
			},
			"source_custom_operating_system_id": schema.StringAttribute{
				Optional:      true,
				Description:   "Source: a copy of this READY Custom Operating System, optionally in another `location`. Changing it replaces the resource.",
				PlanModifiers: replace,
			},
			"state": schema.StringAttribute{
				Computed:    true,
				Description: "\"importing\", \"ready\" or \"failed\".",
			},
			"failure_reason": schema.StringAttribute{
				Computed:    true,
				Description: "Why the import failed; empty unless the state is \"failed\".",
			},
			"size_bytes": schema.Int64Attribute{
				Computed:    true,
				Description: "The disk's size in bytes; zero until the import knows it.",
			},
			"min_disk_gib": schema.Int64Attribute{
				Computed:    true,
				Description: "The smallest disk, in GiB, a Server created from it can have.",
			},
			"created_at": schema.StringAttribute{
				Computed:      true,
				Description:   "When it was created (RFC 3339, UTC).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"timeouts": schema.SingleNestedAttribute{
				Optional:    true,
				Description: "How long to wait.",
				Attributes: map[string]schema.Attribute{
					"create": schema.StringAttribute{
						Optional:    true,
						Description: "How long to wait for the import to finish, as a duration such as \"45m\" or \"2h\". Default \"30m\".",
					},
				},
			},
		},
	}
}

func (r *customOSResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m customOSModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if m.DiskBackup.IsUnknown() || m.BucketObject.IsUnknown() || m.URL.IsUnknown() || m.SourceCustomOSID.IsUnknown() {
		return
	}
	n := 0
	for _, set := range []bool{!m.DiskBackup.IsNull(), !m.BucketObject.IsNull(), !m.URL.IsNull(), !m.SourceCustomOSID.IsNull()} {
		if set {
			n++
		}
	}
	if n != 1 {
		resp.Diagnostics.AddError("Exactly one source is required",
			"Set exactly one of disk_backup, bucket_object, url and source_custom_operating_system_id.")
	}
	if !m.Kind.IsUnknown() && m.Kind.ValueString() == "install_media" {
		if !m.DiskBackup.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root("disk_backup"), "Not a source for installer media", "An installer image comes from bucket_object, url or source_custom_operating_system_id, not from a disk backup.")
		}
		if !m.CloudInit.IsNull() && !m.CloudInit.IsUnknown() && m.CloudInit.ValueBool() || !m.LoginUser.IsNull() && !m.LoginUser.IsUnknown() && m.LoginUser.ValueString() != "" {
			resp.Diagnostics.AddError("cloud_init and login_user do not apply", "An installer image has no cloud-init and no login user.")
		}
		return
	}
	if !m.SourceCustomOSID.IsNull() && !m.SourceCustomOSID.IsUnknown() && (!m.Firmware.IsNull() || !m.TPM.IsNull()) {
		resp.Diagnostics.AddError("firmware and tpm are taken from the source", "A copy of a Custom Operating System takes its source's firmware and tpm: leave them out, and change them on the copy afterwards.")
	}
	if m.SourceCustomOSID.IsNull() && !m.CloudInit.IsUnknown() && m.CloudInit.ValueBool() && !m.LoginUser.IsUnknown() && m.LoginUser.ValueString() == "" {
		resp.Diagnostics.AddAttributeError(path.Root("login_user"), "login_user is required", "login_user is required when cloud_init is true.")
	}
	if !m.Timeouts.IsNull() && !m.Timeouts.IsUnknown() {
		if _, err := createTimeout(m.Timeouts); err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("timeouts"), "Invalid timeout", err.Error())
		}
	}
}

func (r *customOSResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	c, err := clientsFrom(req.ProviderData)
	if err != nil {
		resp.Diagnostics.AddError("Unexpected provider data", err.Error())
		return
	}
	r.clients = c
}

// createTimeout reads timeouts.create, or returns the default.
func createTimeout(o types.Object) (time.Duration, error) {
	if o.IsNull() || o.IsUnknown() {
		return customOSCreateTimeout, nil
	}
	v, ok := o.Attributes()["create"].(basetypes.StringValue)
	if !ok || v.IsNull() || v.IsUnknown() || v.ValueString() == "" {
		return customOSCreateTimeout, nil
	}
	d, err := time.ParseDuration(v.ValueString())
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("timeouts.create must be a positive duration such as \"45m\", got %q", v.ValueString())
	}
	return d, nil
}

func customOSKindToProto(s string) phronv1.CustomOperatingSystemKind {
	switch s {
	case "disk":
		return phronv1.CustomOperatingSystemKind_CUSTOM_OPERATING_SYSTEM_KIND_DISK
	case "install_media":
		return phronv1.CustomOperatingSystemKind_CUSTOM_OPERATING_SYSTEM_KIND_INSTALL_MEDIA
	}
	return phronv1.CustomOperatingSystemKind_CUSTOM_OPERATING_SYSTEM_KIND_UNSPECIFIED
}

func firmwareToProto(s string) phronv1.ServerFirmware {
	switch s {
	case "bios":
		return phronv1.ServerFirmware_SERVER_FIRMWARE_BIOS
	case "uefi":
		return phronv1.ServerFirmware_SERVER_FIRMWARE_UEFI
	case "uefi_secure":
		return phronv1.ServerFirmware_SERVER_FIRMWARE_UEFI_SECURE
	}
	return phronv1.ServerFirmware_SERVER_FIRMWARE_UNSPECIFIED
}

// firmwareWord is the configuration word of a firmware; "" for UNSPECIFIED (a Server of a platform Operating System).
func firmwareWord(f phronv1.ServerFirmware) string {
	if f == phronv1.ServerFirmware_SERVER_FIRMWARE_UNSPECIFIED {
		return ""
	}
	return enumWord("SERVER_FIRMWARE_", f.String())
}

func customOSStateWord(s phronv1.CustomOperatingSystemState) string {
	return enumWord("CUSTOM_OPERATING_SYSTEM_STATE_", s.String())
}

// applyCustomOS copies what the API reports into the model. The computed
// attributes are always set; with full, the configurable ones are taken from
// the API too (Read), otherwise the plan's values stay (Create and Update).
func applyCustomOS(m *customOSModel, c *phronv1.CustomOperatingSystem, full bool) {
	m.ID = types.StringValue(c.GetId())
	m.State = types.StringValue(customOSStateWord(c.GetState()))
	m.FailureReason = types.StringValue(c.GetFailureReason())
	m.SizeBytes = types.Int64Value(c.GetSizeBytes())
	m.MinDiskGiB = types.Int64Value(int64(c.GetMinDiskGib()))
	m.Kind = types.StringValue(enumWord("CUSTOM_OPERATING_SYSTEM_KIND_", c.GetKind().String()))
	m.Firmware = types.StringValue(firmwareWord(c.GetFirmware()))
	m.TPM = types.BoolValue(c.GetTpm())
	m.WorkspaceID = types.StringValue(c.GetWorkspaceId())
	m.Location = types.StringValue(c.GetLocation())
	if ts := c.GetCreatedAt(); ts != nil {
		m.CreatedAt = types.StringValue(ts.AsTime().UTC().Format(time.RFC3339))
	} else if m.CreatedAt.IsUnknown() {
		m.CreatedAt = types.StringValue("")
	}
	if !full {
		return
	}
	m.Name = types.StringValue(c.GetName())
	m.Description = types.StringValue(c.GetDescription())
	m.CloudInit = types.BoolValue(c.GetCloudInit())
	m.LoginUser = types.StringValue(c.GetLoginUser())
	m.DiskBackup = types.ObjectNull(cosDiskBackupAttrTypes)
	m.BucketObject = types.ObjectNull(cosBucketAttrTypes)
	prevURL := m.URL
	m.URL = types.ObjectNull(cosURLAttrTypes)
	m.SourceCustomOSID = types.StringNull()
	switch src := c.GetSource().(type) {
	case *phronv1.CustomOperatingSystem_DiskBackup:
		m.DiskBackup = types.ObjectValueMust(cosDiskBackupAttrTypes, map[string]attr.Value{
			"server_id":      types.StringValue(src.DiskBackup.GetServerId()),
			"disk_backup_id": types.StringValue(src.DiskBackup.GetDiskBackupId()),
		})
	case *phronv1.CustomOperatingSystem_BucketObject:
		m.BucketObject = types.ObjectValueMust(cosBucketAttrTypes, map[string]attr.Value{
			"bucket":     types.StringValue(src.BucketObject.GetBucket()),
			"object_key": types.StringValue(src.BucketObject.GetObjectKey()),
		})
	case *phronv1.CustomOperatingSystem_Url:
		m.URL = urlSourceValue(prevURL, src.Url)
	case *phronv1.CustomOperatingSystem_CustomOperatingSystemId:
		m.SourceCustomOSID = types.StringValue(src.CustomOperatingSystemId)
	}
}

// urlSourceValue is the `url` attribute from what the API shows. The API never shows a query string (a signed URL's
// token), so when the configured address is the shown one plus a query string or a fragment, the configured value
// stays: reading it back would plan a replacement on every run. The checksum is null when none was set.
func urlSourceValue(configured types.Object, shown *phronv1.CustomOperatingSystemUrlSource) types.Object {
	address := shown.GetHttpsUrl()
	sum := types.StringNull()
	if s := shown.GetSha256(); s != "" {
		sum = types.StringValue(s)
	}
	if !configured.IsNull() && !configured.IsUnknown() {
		var c cosURLModel
		if d := configured.As(context.Background(), &c, basetypes.ObjectAsOptions{}); !d.HasError() {
			if strings.EqualFold(withoutQuery(c.HTTPSURL.ValueString()), address) {
				address = c.HTTPSURL.ValueString()
			}
			if strings.EqualFold(c.SHA256.ValueString(), shown.GetSha256()) {
				sum = c.SHA256
			}
		}
	}
	return types.ObjectValueMust(cosURLAttrTypes, map[string]attr.Value{
		"https_url": types.StringValue(address),
		"sha256":    sum,
	})
}

// withoutQuery is an address up to its query string or fragment.
func withoutQuery(address string) string {
	if i := strings.IndexAny(address, "?#"); i >= 0 {
		return address[:i]
	}
	return address
}

func (m *customOSModel) createRequest(ctx context.Context, requestID string) (*phronv1.CreateCustomOperatingSystemRequest, error) {
	req := &phronv1.CreateCustomOperatingSystemRequest{
		RequestId:   requestID,
		Name:        m.Name.ValueString(),
		Description: m.Description.ValueString(),
		WorkspaceId: m.WorkspaceID.ValueString(),
		Location:    m.Location.ValueString(),
		CloudInit:   m.CloudInit.ValueBool(),
		LoginUser:   m.LoginUser.ValueString(),
		Kind:        customOSKindToProto(m.Kind.ValueString()),
		Firmware:    firmwareToProto(m.Firmware.ValueString()),
		Tpm:         m.TPM.ValueBool(),
	}
	switch {
	case !m.DiskBackup.IsNull() && !m.DiskBackup.IsUnknown():
		var s cosDiskBackupModel
		if d := m.DiskBackup.As(ctx, &s, basetypes.ObjectAsOptions{}); d.HasError() {
			return nil, fmt.Errorf("reading disk_backup: %s", d.Errors()[0].Detail())
		}
		req.Source = &phronv1.CreateCustomOperatingSystemRequest_DiskBackup{DiskBackup: &phronv1.CustomOperatingSystemDiskBackupSource{
			ServerId: s.ServerID.ValueString(), DiskBackupId: s.DiskBackupID.ValueString(),
		}}
	case !m.BucketObject.IsNull() && !m.BucketObject.IsUnknown():
		var b cosBucketModel
		if d := m.BucketObject.As(ctx, &b, basetypes.ObjectAsOptions{}); d.HasError() {
			return nil, fmt.Errorf("reading bucket_object: %s", d.Errors()[0].Detail())
		}
		req.Source = &phronv1.CreateCustomOperatingSystemRequest_BucketObject{BucketObject: &phronv1.CustomOperatingSystemBucketSource{
			Bucket: b.Bucket.ValueString(), ObjectKey: b.ObjectKey.ValueString(),
		}}
	case !m.URL.IsNull() && !m.URL.IsUnknown():
		var u cosURLModel
		if d := m.URL.As(ctx, &u, basetypes.ObjectAsOptions{}); d.HasError() {
			return nil, fmt.Errorf("reading url: %s", d.Errors()[0].Detail())
		}
		req.Source = &phronv1.CreateCustomOperatingSystemRequest_Url{Url: &phronv1.CustomOperatingSystemUrlSource{
			HttpsUrl: u.HTTPSURL.ValueString(), Sha256: u.SHA256.ValueString(),
		}}
	case !m.SourceCustomOSID.IsNull() && !m.SourceCustomOSID.IsUnknown():
		req.Source = &phronv1.CreateCustomOperatingSystemRequest_CustomOperatingSystemId{CustomOperatingSystemId: m.SourceCustomOSID.ValueString()}
	default:
		return nil, fmt.Errorf("no source is set")
	}
	return req, nil
}

// waitCustomOS polls GetCustomOperatingSystem until the import is READY. A
// FAILED import ends the wait with its failure reason.
func (r *customOSResource) waitCustomOS(ctx context.Context, id string, timeout time.Duration) (*phronv1.CustomOperatingSystem, error) {
	var last *phronv1.CustomOperatingSystem
	err := pollUntil(ctx, "the Custom Operating System to be ready", timeout, func(ctx context.Context) (bool, error) {
		res, err := r.clients.Server.GetCustomOperatingSystem(ctx, connect.NewRequest(&phronv1.GetCustomOperatingSystemRequest{CustomOperatingSystemId: id}))
		if err != nil {
			return false, err
		}
		last = res.Msg.GetCustomOperatingSystem()
		switch last.GetState() {
		case phronv1.CustomOperatingSystemState_CUSTOM_OPERATING_SYSTEM_STATE_READY:
			return true, nil
		case phronv1.CustomOperatingSystemState_CUSTOM_OPERATING_SYSTEM_STATE_FAILED:
			return false, fmt.Errorf("the import of Custom Operating System %s failed: %s", id, last.GetFailureReason())
		}
		return false, nil
	})
	return last, err
}

// doCreate creates the Custom Operating System and waits until it is ready.
// The model gets its id as soon as the API accepted the request, so a failed
// wait still leaves it in state (tainted) and the next apply replaces it. The
// request id is made once and reused across the call's own retries.
func (r *customOSResource) doCreate(ctx context.Context, m *customOSModel) error {
	timeout, err := createTimeout(m.Timeouts)
	if err != nil {
		return err
	}
	requestID, err := newRequestID()
	if err != nil {
		return err
	}
	req, err := m.createRequest(ctx, requestID)
	if err != nil {
		return err
	}
	var created *phronv1.CustomOperatingSystem
	err = retryUnavailable(ctx, func() error {
		res, err := r.clients.Server.CreateCustomOperatingSystem(ctx, connect.NewRequest(req))
		if err != nil {
			return err
		}
		created = res.Msg.GetCustomOperatingSystem()
		return nil
	})
	if err != nil {
		return err
	}
	applyCustomOS(m, created, false)
	m.CloudInit, m.LoginUser = types.BoolValue(created.GetCloudInit()), types.StringValue(created.GetLoginUser())

	final, err := r.waitCustomOS(ctx, created.GetId(), timeout)
	if final != nil {
		applyCustomOS(m, final, false)
		m.CloudInit, m.LoginUser = types.BoolValue(final.GetCloudInit()), types.StringValue(final.GetLoginUser())
	}
	return err
}

func (r *customOSResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m customOSModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Unknown computed values must not reach state if the create fails early.
	m.ID, m.State, m.FailureReason = types.StringUnknown(), types.StringUnknown(), types.StringUnknown()
	m.SizeBytes, m.MinDiskGiB, m.CreatedAt = types.Int64Unknown(), types.Int64Unknown(), types.StringUnknown()
	err := r.doCreate(ctx, &m)
	if err != nil {
		addErr(&resp.Diagnostics, "Creating the Custom Operating System failed", err)
	}
	if !m.ID.IsUnknown() {
		fillUnknownCustomOS(&m)
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	}
}

// fillUnknownCustomOS turns any value still unknown into a known empty one, so
// a half-finished create can be written to state.
func fillUnknownCustomOS(m *customOSModel) {
	if m.State.IsUnknown() {
		m.State = types.StringValue("")
	}
	if m.FailureReason.IsUnknown() {
		m.FailureReason = types.StringValue("")
	}
	if m.SizeBytes.IsUnknown() {
		m.SizeBytes = types.Int64Value(0)
	}
	if m.MinDiskGiB.IsUnknown() {
		m.MinDiskGiB = types.Int64Value(0)
	}
	if m.CreatedAt.IsUnknown() {
		m.CreatedAt = types.StringValue("")
	}
	if m.WorkspaceID.IsUnknown() {
		m.WorkspaceID = types.StringValue("")
	}
	if m.Location.IsUnknown() {
		m.Location = types.StringValue("")
	}
	if m.Kind.IsUnknown() {
		m.Kind = types.StringValue("")
	}
	if m.Firmware.IsUnknown() {
		m.Firmware = types.StringValue("")
	}
	if m.TPM.IsUnknown() {
		m.TPM = types.BoolValue(false)
	}
}

func (r *customOSResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m customOSModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	res, err := r.clients.Server.GetCustomOperatingSystem(ctx, connect.NewRequest(&phronv1.GetCustomOperatingSystemRequest{CustomOperatingSystemId: m.ID.ValueString()}))
	if isNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addErr(&resp.Diagnostics, "Reading the Custom Operating System failed", err)
		return
	}
	if m.Timeouts.IsUnknown() {
		m.Timeouts = types.ObjectNull(timeoutsAttrTypes)
	}
	applyCustomOS(&m, res.Msg.GetCustomOperatingSystem(), true)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Update changes the name, description, cloud_init and login_user; everything
// else forces a replacement.
func (r *customOSResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior customOSModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.ID = prior.ID
	name, desc, ci, user := plan.Name.ValueString(), plan.Description.ValueString(), plan.CloudInit.ValueBool(), plan.LoginUser.ValueString()
	upd := &phronv1.UpdateCustomOperatingSystemRequest{
		CustomOperatingSystemId: prior.ID.ValueString(),
		Name:                    &name,
		Description:             &desc,
	}
	// An installer image has no cloud-init and no login user.
	if prior.Kind.ValueString() != "install_media" {
		upd.CloudInit, upd.LoginUser = &ci, &user
	}
	if fw := firmwareToProto(plan.Firmware.ValueString()); fw != phronv1.ServerFirmware_SERVER_FIRMWARE_UNSPECIFIED && plan.Firmware.ValueString() != prior.Firmware.ValueString() {
		upd.Firmware = &fw
	}
	if !plan.TPM.IsUnknown() && !plan.TPM.IsNull() && plan.TPM.ValueBool() != prior.TPM.ValueBool() {
		tpm := plan.TPM.ValueBool()
		upd.Tpm = &tpm
	}
	res, err := r.clients.Server.UpdateCustomOperatingSystem(ctx, connect.NewRequest(upd))
	if err != nil {
		addErr(&resp.Diagnostics, "Updating the Custom Operating System failed", err)
		return
	}
	applyCustomOS(&plan, res.Msg.GetCustomOperatingSystem(), false)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *customOSResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m customOSModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.clients.Server.DeleteCustomOperatingSystem(ctx, connect.NewRequest(&phronv1.DeleteCustomOperatingSystemRequest{CustomOperatingSystemId: m.ID.ValueString()}))
	if err != nil && !isNotFound(err) {
		addErr(&resp.Diagnostics, "Deleting the Custom Operating System failed", err)
	}
}

func (r *customOSResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
