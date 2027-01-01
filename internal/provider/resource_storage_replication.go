package provider

import (
	"context"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

var (
	_ resource.Resource                = (*storageReplicationRuleResource)(nil)
	_ resource.ResourceWithConfigure   = (*storageReplicationRuleResource)(nil)
	_ resource.ResourceWithImportState = (*storageReplicationRuleResource)(nil)
	_ resource.Resource                = (*storageLocationReplicationResource)(nil)
	_ resource.ResourceWithConfigure   = (*storageLocationReplicationResource)(nil)
	_ resource.ResourceWithImportState = (*storageLocationReplicationResource)(nil)
)

// NewStorageReplicationRuleResource returns the phron_storage_replication_rule resource.
func NewStorageReplicationRuleResource() resource.Resource { return &storageReplicationRuleResource{} }

type storageReplicationRuleResource struct {
	clients *Clients
}

type storageReplicationRuleModel struct {
	ID                types.String `tfsdk:"id"`
	WorkspaceID       types.String `tfsdk:"workspace_id"`
	SourceBucket      types.String `tfsdk:"source_bucket"`
	SourceDedicated   types.String `tfsdk:"source_dedicated_storage_id"`
	DestinationBucket types.String `tfsdk:"destination_bucket"`
	DestDedicated     types.String `tfsdk:"destination_dedicated_storage_id"`
	KeyPrefix         types.String `tfsdk:"key_prefix"`
	ReplicateDeletes  types.Bool   `tfsdk:"replicate_deletes"`
	Paused            types.Bool   `tfsdk:"paused"`
	State             types.String `tfsdk:"state"`
	Failure           types.String `tfsdk:"failure"`
	// A destination at another provider. The API returns the endpoint and the region, never the key.
	DestEndpoint    types.String `tfsdk:"destination_endpoint"`
	DestRegion      types.String `tfsdk:"destination_region"`
	DestAccessKeyID types.String `tfsdk:"destination_access_key_id"`
	DestSecretKey   types.String `tfsdk:"destination_secret_access_key"`
}

// externalKey is nil without a key in the configuration.
func (m *storageReplicationRuleModel) externalKey() *phronv1.StorageExternalKey {
	if m.DestAccessKeyID.ValueString() == "" {
		return nil
	}
	return &phronv1.StorageExternalKey{AccessKeyId: m.DestAccessKeyID.ValueString(), SecretAccessKey: m.DestSecretKey.ValueString()}
}

func (m *storageReplicationRuleModel) destination() *phronv1.StorageBucketRef {
	ref := &phronv1.StorageBucketRef{BucketName: m.DestinationBucket.ValueString(), DedicatedHiveId: m.DestDedicated.ValueString()}
	if m.DestEndpoint.ValueString() != "" {
		ref.External = &phronv1.StorageExternalBucket{
			Endpoint: m.DestEndpoint.ValueString(), Region: m.DestRegion.ValueString(), Key: m.externalKey(),
		}
	}
	return ref
}

// sendsKey says whether an update gives Phron the key again: it changed, the rule is resumed (pausing deletes the key
// Phron holds), or Phron says it has none. Phron tries a key it is given with an object of its own, so not otherwise.
func (m *storageReplicationRuleModel) sendsKey(prior *storageReplicationRuleModel) bool {
	if m.DestEndpoint.ValueString() == "" || m.Paused.ValueBool() {
		return false
	}
	return !m.DestAccessKeyID.Equal(prior.DestAccessKeyID) || !m.DestSecretKey.Equal(prior.DestSecretKey) ||
		prior.Paused.ValueBool() || prior.Failure.ValueString() == "key_needed"
}

func (r *storageReplicationRuleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_storage_replication_rule"
}

func replicationID() schema.StringAttribute {
	return schema.StringAttribute{
		Computed:      true,
		Description:   "The id.",
		PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
	}
}

func replicationWorkspace() schema.StringAttribute {
	return schema.StringAttribute{
		Optional:      true,
		Description:   "The Workspace. Empty means the Organization's default Workspace. Changing it replaces the resource.",
		PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
	}
}

func (r *storageReplicationRuleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		Description: "Copies one bucket into another bucket of the same Workspace, in another location or the same one: every new object, and the objects that are already there. Versioning is turned on for both buckets and stays on. A copy in Phron is billed as stored data; copying is free. A bucket can have at most 2 rules. Each bucket is in shared storage or in a dedicated storage. The destination can also be a bucket at another S3-compatible provider (destination_endpoint): what is sent there is billed as internet data transfer of the source's storage, also what the provider refuses. Destroying the resource stops the copying; both buckets and everything in them stay.",
		Attributes: map[string]schema.Attribute{
			"id":           replicationID(),
			"workspace_id": replicationWorkspace(),
			"source_bucket": schema.StringAttribute{
				Required:      true,
				Description:   "The full name of the bucket to copy (phron_storage_bucket.full_name). Changing it replaces the resource.",
				PlanModifiers: replace,
			},
			"source_dedicated_storage_id": schema.StringAttribute{
				Optional:      true,
				Description:   "The dedicated storage (phron_dedicated_storage.id) the source bucket is in. Unset: shared storage. Changing it replaces the resource.",
				PlanModifiers: replace,
			},
			"destination_dedicated_storage_id": schema.StringAttribute{
				Optional:      true,
				Description:   "The dedicated storage (phron_dedicated_storage.id) the destination bucket is in. Unset: shared storage. Changing it replaces the resource.",
				PlanModifiers: replace,
			},
			"destination_bucket": schema.StringAttribute{
				Required:      true,
				Description:   "The full name of the bucket to copy into; with destination_endpoint, the bucket's name at that provider. It must be empty, unless it already is the copy of this bucket or is copied into it. It needs Object Lock when the source has it. Changing it replaces the resource.",
				PlanModifiers: replace,
			},
			"destination_endpoint": schema.StringAttribute{
				Optional:    true,
				Description: "The S3 address of another provider, such as https://s3.eu-central-003.example.com: https on port 443, a host name with an IPv6 address, no path. Set, the destination bucket is there: it must exist, be empty and have versioning on. Changing it replaces the resource.",
				Validators: []validator.String{
					stringvalidator.AlsoRequires(path.MatchRoot("destination_region"), path.MatchRoot("destination_access_key_id"), path.MatchRoot("destination_secret_access_key")),
					stringvalidator.ConflictsWith(path.MatchRoot("destination_dedicated_storage_id")),
				},
				PlanModifiers: replace,
			},
			"destination_region": schema.StringAttribute{
				Optional:      true,
				Description:   "The region the other provider's signatures use. Changing it replaces the resource.",
				Validators:    []validator.String{stringvalidator.AlsoRequires(path.MatchRoot("destination_endpoint"))},
				PlanModifiers: replace,
			},
			"destination_access_key_id": schema.StringAttribute{
				Optional:    true,
				Description: "The id of an access key of the other provider that can list the bucket, read its settings, and read, write and delete its objects.",
				Validators:  []validator.String{stringvalidator.AlsoRequires(path.MatchRoot("destination_endpoint"), path.MatchRoot("destination_secret_access_key"))},
			},
			"destination_secret_access_key": schema.StringAttribute{
				Optional:    true,
				Sensitive:   true,
				Description: "That key's secret. Terraform keeps it in the state; Phron stores it encrypted and never returns it.",
				Validators:  []validator.String{stringvalidator.AlsoRequires(path.MatchRoot("destination_access_key_id"))},
			},
			"key_prefix": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Default:       stringdefault.StaticString(""),
				Description:   "Copy only objects whose key starts with this. Default: all objects. Changing it replaces the resource.",
				PlanModifiers: replace,
			},
			"replicate_deletes": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
				Description: "Whether deleting an object in the source also deletes it in the copy (default false). The copy keeps the object's older versions either way.",
			},
			"paused": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
				Description: "Pauses the copying (default false). What is written meanwhile is copied when it resumes.",
			},
			"state": schema.StringAttribute{
				Computed:    true,
				Description: "How far the copy has got when it was last read: setting_up, copying, up_to_date, paused or failing.",
			},
			"failure": schema.StringAttribute{
				Computed:    true,
				Description: "Why the rule is failing: bucket_missing, versioning_off, destination_blocked, source_taken_down, internal, or for another provider source_stopped, key_needed, key_refused or unreachable. Empty otherwise.",
			},
		},
	}
}

func (r *storageReplicationRuleResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	configureResource(req, resp, &r.clients)
}

// dedicatedStorage is the id as the state holds it: null for shared storage, unless the configuration says "".
func dedicatedStorage(held types.String, id string) types.String {
	if id == "" && held.ValueString() == "" {
		if held.IsUnknown() {
			return types.StringNull()
		}
		return held
	}
	if id == "" {
		return types.StringNull()
	}
	return types.StringValue(id)
}

func (m *storageReplicationRuleModel) fill(rule *phronv1.StorageReplicationRule) {
	m.SourceDedicated = dedicatedStorage(m.SourceDedicated, rule.GetSource().GetDedicatedHiveId())
	m.DestDedicated = dedicatedStorage(m.DestDedicated, rule.GetDestination().GetDedicatedHiveId())
	m.ID = types.StringValue(rule.GetId())
	m.SourceBucket = types.StringValue(rule.GetSource().GetBucketName())
	m.DestinationBucket = types.StringValue(rule.GetDestination().GetBucketName())
	if outside := rule.GetDestination().GetExternal(); outside != nil {
		// The configured spelling of the address stays; an import takes the API's.
		if m.DestEndpoint.ValueString() == "" {
			m.DestEndpoint = types.StringValue(outside.GetEndpoint())
			m.DestRegion = types.StringValue(outside.GetRegion())
		}
	}
	m.KeyPrefix = types.StringValue(rule.GetKeyPrefix())
	m.ReplicateDeletes = types.BoolValue(rule.GetReplicateDeletes())
	m.Paused = types.BoolValue(rule.GetState() == phronv1.StorageReplicationState_STORAGE_REPLICATION_STATE_PAUSED)
	m.State = types.StringValue(enumWord("STORAGE_REPLICATION_STATE_", rule.GetState().String()))
	m.Failure = types.StringValue("")
	if f := rule.GetFailure(); f != phronv1.StorageReplicationFailure_STORAGE_REPLICATION_FAILURE_UNSPECIFIED {
		m.Failure = types.StringValue(enumWord("STORAGE_REPLICATION_FAILURE_", f.String()))
	}
}

// doUpdate applies m; key is the other provider's key when Phron is to have it again, else nil.
func (r *storageReplicationRuleResource) doUpdate(ctx context.Context, m *storageReplicationRuleModel, key *phronv1.StorageExternalKey) error {
	res, err := r.clients.Storage.UpdateStorageReplicationRule(ctx, connect.NewRequest(&phronv1.UpdateStorageReplicationRuleRequest{
		WorkspaceId:      m.WorkspaceID.ValueString(),
		RuleId:           m.ID.ValueString(),
		Paused:           m.Paused.ValueBoolPointer(),
		ReplicateDeletes: m.ReplicateDeletes.ValueBoolPointer(),
		ExternalKey:      key,
	}))
	if err != nil {
		return err
	}
	m.fill(res.Msg.GetRule())
	return nil
}

// doCreate makes the rule, then pauses it when asked. created is true once the rule exists, also when the pause failed.
func (r *storageReplicationRuleResource) doCreate(ctx context.Context, m *storageReplicationRuleModel) (created bool, err error) {
	res, err := r.clients.Storage.CreateStorageReplicationRule(ctx, connect.NewRequest(&phronv1.CreateStorageReplicationRuleRequest{
		WorkspaceId:      m.WorkspaceID.ValueString(),
		Source:           &phronv1.StorageBucketRef{BucketName: m.SourceBucket.ValueString(), DedicatedHiveId: m.SourceDedicated.ValueString()},
		Destination:      m.destination(),
		KeyPrefix:        m.KeyPrefix.ValueString(),
		ReplicateDeletes: m.ReplicateDeletes.ValueBool(),
	}))
	if err != nil {
		return false, err
	}
	paused := m.Paused
	m.fill(res.Msg.GetRule())
	if !paused.ValueBool() {
		return true, nil
	}
	want := *m
	want.Paused = paused
	if err := r.doUpdate(ctx, &want, nil); err != nil {
		return true, err
	}
	*m = want
	return true, nil
}

func (r *storageReplicationRuleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m storageReplicationRuleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	created, err := r.doCreate(ctx, &m)
	if created {
		saveState(ctx, &resp.State, &m, &resp.Diagnostics)
	}
	if err != nil {
		addErr(&resp.Diagnostics, "Creating the replication rule failed", err)
	}
}

func (r *storageReplicationRuleResource) doRead(ctx context.Context, m *storageReplicationRuleModel) (gone bool, err error) {
	res, err := r.clients.Storage.ListStorageReplicationRules(ctx, connect.NewRequest(&phronv1.ListStorageReplicationRulesRequest{
		WorkspaceId: m.WorkspaceID.ValueString(),
	}))
	if isNotFound(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	for _, rule := range res.Msg.GetRules() {
		if rule.GetId() == m.ID.ValueString() {
			m.fill(rule)
			return false, nil
		}
	}
	return true, nil
}

func (r *storageReplicationRuleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m storageReplicationRuleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	gone, err := r.doRead(ctx, &m)
	if err != nil {
		addErr(&resp.Diagnostics, "Reading the replication rule failed", err)
		return
	}
	if gone {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *storageReplicationRuleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m storageReplicationRuleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var prior storageReplicationRuleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var key *phronv1.StorageExternalKey
	if m.sendsKey(&prior) {
		key = m.externalKey()
	}
	if err := r.doUpdate(ctx, &m, key); err != nil {
		addErr(&resp.Diagnostics, "Changing the replication rule failed", err)
		return
	}
	saveState(ctx, &resp.State, &m, &resp.Diagnostics)
}

func (r *storageReplicationRuleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m storageReplicationRuleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.clients.Storage.DeleteStorageReplicationRule(ctx, connect.NewRequest(&phronv1.DeleteStorageReplicationRuleRequest{
		WorkspaceId: m.WorkspaceID.ValueString(),
		RuleId:      m.ID.ValueString(),
	}))
	if err != nil && !isNotFound(err) {
		addErr(&resp.Diagnostics, "Removing the replication rule failed", err)
	}
}

// ImportState imports a rule of the default Workspace by its id.
func (r *storageReplicationRuleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// NewStorageLocationReplicationResource returns the phron_storage_location_replication resource.
func NewStorageLocationReplicationResource() resource.Resource {
	return &storageLocationReplicationResource{}
}

type storageLocationReplicationResource struct {
	clients *Clients
}

type storageLocationReplicationModel struct {
	ID                  types.String `tfsdk:"id"`
	WorkspaceID         types.String `tfsdk:"workspace_id"`
	SourceLocation      types.String `tfsdk:"source_location"`
	DestinationLocation types.String `tfsdk:"destination_location"`
	SourceDedicated     types.String `tfsdk:"source_dedicated_storage_id"`
	DestDedicated       types.String `tfsdk:"destination_dedicated_storage_id"`
	ReplicateDeletes    types.Bool   `tfsdk:"replicate_deletes"`
	UncoveredBuckets    types.Int64  `tfsdk:"uncovered_buckets"`
	UncoveredReason     types.String `tfsdk:"uncovered_reason"`
}

func (r *storageLocationReplicationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_storage_location_replication"
}

func (r *storageLocationReplicationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	// Phron answers the location of a dedicated storage, so the location is computed where it is not set.
	location := []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplaceIfConfigured()}
	resp.Schema = schema.Schema{
		Description: "Copies every bucket of one storage to another: the Workspace's shared storage in a location, or a dedicated storage. Each bucket gets a replication rule into a bucket of the same name there, and so does every bucket made later, within minutes. The terms of phron_storage_replication_rule hold for each rule. Destroying the resource stops the copying; every copy stays.",
		Attributes: map[string]schema.Attribute{
			"id":           replicationID(),
			"workspace_id": replicationWorkspace(),
			"source_location": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Description:   "The location id (fsn1 or hel1) of the shared storage whose buckets are copied. Set either this or source_dedicated_storage_id. Changing it replaces the resource.",
				Validators:    []validator.String{stringvalidator.ExactlyOneOf(path.MatchRoot("source_dedicated_storage_id"))},
				PlanModifiers: location,
			},
			"destination_location": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Description:   "The location id of the shared storage the copies go to. Storage is created there when the Workspace has none. Set either this or destination_dedicated_storage_id. Changing it replaces the resource.",
				Validators:    []validator.String{stringvalidator.ExactlyOneOf(path.MatchRoot("destination_dedicated_storage_id"))},
				PlanModifiers: location,
			},
			"source_dedicated_storage_id": schema.StringAttribute{
				Optional:      true,
				Description:   "The dedicated storage (phron_dedicated_storage.id) whose buckets are copied. Changing it replaces the resource.",
				PlanModifiers: replace,
			},
			"destination_dedicated_storage_id": schema.StringAttribute{
				Optional:      true,
				Description:   "The dedicated storage (phron_dedicated_storage.id) the copies go to. Changing it replaces the resource.",
				PlanModifiers: replace,
			},
			"replicate_deletes": schema.BoolAttribute{
				Optional:      true,
				Computed:      true,
				Default:       booldefault.StaticBool(false),
				Description:   "Whether each rule copies deletes (default false). Changing it replaces the resource.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.RequiresReplace()},
			},
			"uncovered_buckets": schema.Int64Attribute{
				Computed:    true,
				Description: "Buckets that could not get a copy when it was last read. Phron keeps trying.",
			},
			"uncovered_reason": schema.StringAttribute{
				Computed:    true,
				Description: "Why the first of those buckets could not get one. Empty when all have one.",
			},
		},
	}
}

func (r *storageLocationReplicationResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	configureResource(req, resp, &r.clients)
}

func (m *storageLocationReplicationModel) fill(l *phronv1.StorageLocationReplication) {
	m.ID = types.StringValue(l.GetId())
	m.SourceLocation = types.StringValue(l.GetSourceLocation())
	m.DestinationLocation = types.StringValue(l.GetDestinationLocation())
	m.SourceDedicated = dedicatedStorage(m.SourceDedicated, l.GetSourceDedicatedHiveId())
	m.DestDedicated = dedicatedStorage(m.DestDedicated, l.GetDestinationDedicatedHiveId())
	m.ReplicateDeletes = types.BoolValue(l.GetReplicateDeletes())
	m.UncoveredBuckets = types.Int64Value(l.GetUncoveredBuckets())
	m.UncoveredReason = types.StringValue(l.GetUncoveredReason())
}

func (r *storageLocationReplicationResource) doCreate(ctx context.Context, m *storageLocationReplicationModel) error {
	res, err := r.clients.Storage.CreateStorageLocationReplication(ctx, connect.NewRequest(&phronv1.CreateStorageLocationReplicationRequest{
		WorkspaceId:                m.WorkspaceID.ValueString(),
		SourceLocation:             m.SourceLocation.ValueString(),
		DestinationLocation:        m.DestinationLocation.ValueString(),
		SourceDedicatedHiveId:      m.SourceDedicated.ValueString(),
		DestinationDedicatedHiveId: m.DestDedicated.ValueString(),
		ReplicateDeletes:           m.ReplicateDeletes.ValueBool(),
	}))
	if err != nil {
		return err
	}
	m.fill(res.Msg.GetLocationReplication())
	return nil
}

func (r *storageLocationReplicationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m storageLocationReplicationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.doCreate(ctx, &m); err != nil {
		addErr(&resp.Diagnostics, "Replicating the location failed", err)
		return
	}
	saveState(ctx, &resp.State, &m, &resp.Diagnostics)
}

func (r *storageLocationReplicationResource) doRead(ctx context.Context, m *storageLocationReplicationModel) (gone bool, err error) {
	res, err := r.clients.Storage.ListStorageReplicationRules(ctx, connect.NewRequest(&phronv1.ListStorageReplicationRulesRequest{
		WorkspaceId: m.WorkspaceID.ValueString(),
	}))
	if isNotFound(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	for _, l := range res.Msg.GetLocationReplications() {
		if l.GetId() == m.ID.ValueString() {
			m.fill(l)
			return false, nil
		}
	}
	return true, nil
}

func (r *storageLocationReplicationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m storageLocationReplicationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	gone, err := r.doRead(ctx, &m)
	if err != nil {
		addErr(&resp.Diagnostics, "Reading the location replication failed", err)
		return
	}
	if gone {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Update has nothing to send: every argument replaces the resource.
func (r *storageLocationReplicationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m storageLocationReplicationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *storageLocationReplicationResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m storageLocationReplicationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.clients.Storage.DeleteStorageLocationReplication(ctx, connect.NewRequest(&phronv1.DeleteStorageLocationReplicationRequest{
		WorkspaceId:           m.WorkspaceID.ValueString(),
		LocationReplicationId: m.ID.ValueString(),
	}))
	if err != nil && !isNotFound(err) {
		addErr(&resp.Diagnostics, "Turning the location replication off failed", err)
	}
}

// ImportState imports one of the default Workspace by its id.
func (r *storageLocationReplicationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
