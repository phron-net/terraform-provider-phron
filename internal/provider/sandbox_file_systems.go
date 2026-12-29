package provider

// The File Systems of a Sandbox and of a Sandbox Template. A list has no order, so it is a set; an `access` that is left
// out is `read_write`, and stays left out in the state.

import (
	"context"
	"fmt"
	"regexp"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	phronv1 "github.com/phron-net/api/gen/zonhoren/phron/v1"
)

// maxFileSystems is the most File Systems one Sandbox or template takes.
const maxFileSystems = 4

// mountPath is an absolute path other than `/`, with no `:`, no empty part and no trailing `/`. The API checks the rest.
var mountPath = regexp.MustCompile(`^(/[^/:]+)+$`)

var fileSystemType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"file_system_id": types.StringType,
	"path":           types.StringType,
	"access":         types.StringType,
}}

type fileSystemAttachmentModel struct {
	FileSystemID types.String `tfsdk:"file_system_id"`
	Path         types.String `tfsdk:"path"`
	Access       types.String `tfsdk:"access"`
}

// fileSystemAttributes are the attributes of one entry of a resource's `file_systems`.
func fileSystemAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"file_system_id": schema.StringAttribute{
			Required:    true,
			Description: "The `phron_file_system`, in the same Workspace and Location as the Sandbox. Each Shared File System once.",
		},
		"path": schema.StringAttribute{
			Required: true,
			Description: "The folder the Sandbox sees it in, such as `/data`: an absolute path of at most 255 bytes, not under `/proc`, `/sys` or `/dev`, " +
				"and not the same as, or inside, another entry's.",
			Validators: []validator.String{
				stringvalidator.LengthAtMost(255),
				stringvalidator.RegexMatches(mountPath, "must be an absolute path other than /, without :, // or a trailing /"),
			},
		},
		"access": schema.StringAttribute{
			Optional:    true,
			Description: "`read_write` (the default) or `read_only`, which refuses every write in the folder.",
			Validators:  []validator.String{stringvalidator.OneOf("read_write", "read_only")},
		},
	}
}

func fileSystemDataAttributes() map[string]dsschema.Attribute {
	return map[string]dsschema.Attribute{
		"file_system_id": dsschema.StringAttribute{Computed: true, Description: "The Shared File System."},
		"path":           dsschema.StringAttribute{Computed: true, Description: "The folder a Sandbox sees it in."},
		"access":         dsschema.StringAttribute{Computed: true, Description: "`read_write` or `read_only`."},
	}
}

func accessWord(a phronv1.SandboxFileSystemAccess) string {
	if a == phronv1.SandboxFileSystemAccess_SANDBOX_FILE_SYSTEM_ACCESS_READ_ONLY {
		return "read_only"
	}
	return "read_write"
}

// fileSystemsProto is the list a set names; a null or unknown set names none.
func fileSystemsProto(ctx context.Context, set types.Set, diags *diag.Diagnostics) []*phronv1.SandboxFileSystem {
	if set.IsNull() || set.IsUnknown() {
		return nil
	}
	var entries []fileSystemAttachmentModel
	diags.Append(set.ElementsAs(ctx, &entries, false)...)
	out := make([]*phronv1.SandboxFileSystem, 0, len(entries))
	for _, e := range entries {
		access := phronv1.SandboxFileSystemAccess_SANDBOX_FILE_SYSTEM_ACCESS_READ_WRITE
		if e.Access.ValueString() == "read_only" {
			access = phronv1.SandboxFileSystemAccess_SANDBOX_FILE_SYSTEM_ACCESS_READ_ONLY
		}
		out = append(out, &phronv1.SandboxFileSystem{FileSystemId: e.FileSystemID.ValueString(), Path: e.Path.ValueString(), Access: access})
	}
	return out
}

// fileSystemsValue is the set of what the API reports. An entry that `prior` has at the same path without `access`
// stays without it while the API says `read_write`.
func fileSystemsValue(ctx context.Context, prior types.Set, reported []*phronv1.SandboxFileSystem, diags *diag.Diagnostics) types.Set {
	leftOut := map[string]bool{}
	if !prior.IsNull() && !prior.IsUnknown() {
		var entries []fileSystemAttachmentModel
		diags.Append(prior.ElementsAs(ctx, &entries, false)...)
		for _, e := range entries {
			leftOut[e.Path.ValueString()] = e.Access.IsNull()
		}
	}
	entries := make([]fileSystemAttachmentModel, 0, len(reported))
	for _, f := range reported {
		access := types.StringValue(accessWord(f.GetAccess()))
		if leftOut[f.GetPath()] && access.ValueString() == "read_write" {
			access = types.StringNull()
		}
		entries = append(entries, fileSystemAttachmentModel{
			FileSystemID: types.StringValue(f.GetFileSystemId()), Path: types.StringValue(f.GetPath()), Access: access,
		})
	}
	set, d := types.SetValueFrom(ctx, fileSystemType, entries)
	diags.Append(d...)
	return set
}

// sameFileSystems is whether two lists attach the same, in any order.
func sameFileSystems(a, b []*phronv1.SandboxFileSystem) bool {
	if len(a) != len(b) {
		return false
	}
	key := func(f *phronv1.SandboxFileSystem) string {
		return fmt.Sprintf("%q %q %s", f.GetFileSystemId(), f.GetPath(), accessWord(f.GetAccess()))
	}
	have := map[string]bool{}
	for _, f := range a {
		have[key(f)] = true
	}
	for _, f := range b {
		if !have[key(f)] {
			return false
		}
	}
	return true
}

// replaceWhenOtherFileSystems replaces a template when its list attaches something else. `access` written out or left
// out as `read_write` is the same list, so an imported template is not replaced for it.
func replaceWhenOtherFileSystems() planmodifier.Set {
	const why = "Changing the Shared File Systems replaces the template."
	return setplanmodifier.RequiresReplaceIf(func(ctx context.Context, req planmodifier.SetRequest, resp *setplanmodifier.RequiresReplaceIfFuncResponse) {
		before := fileSystemsProto(ctx, req.StateValue, &resp.Diagnostics)
		after := fileSystemsProto(ctx, req.PlanValue, &resp.Diagnostics)
		resp.RequiresReplace = req.PlanValue.IsUnknown() || !sameFileSystems(before, after)
	}, why, why)
}

// setFileSystems makes the Sandbox's list the wanted one. The API changes the list of a paused Sandbox only, so a
// running one is paused, changed and resumed: its files are kept and its programs start again. A Sandbox that is paused
// already stays paused, and the list applies when it is next resumed.
func (r *sandboxResource) setFileSystems(ctx context.Context, id string, wanted []*phronv1.SandboxFileSystem) error {
	sb, err := getSandbox(ctx, r.clients, id)
	if err != nil {
		return err
	}
	if sameFileSystems(sb.GetFileSystems(), wanted) {
		return nil
	}
	wasRunning := sb.GetState() == phronv1.SandboxState_SANDBOX_STATE_RUNNING
	if wasRunning {
		if _, err := r.clients.Sandbox.PauseSandbox(ctx, connect.NewRequest(&phronv1.PauseSandboxRequest{SandboxId: id})); err != nil {
			return fmt.Errorf("pausing the Sandbox to change its Shared File Systems: %w", err)
		}
		if _, err := awaitState(ctx, "the Sandbox to be paused", sandboxTimeout,
			func(ctx context.Context) (*phronv1.Sandbox, error) { return getSandbox(ctx, r.clients, id) },
			func(sb *phronv1.Sandbox) (bool, error) {
				return sb.GetState() == phronv1.SandboxState_SANDBOX_STATE_PAUSED, nil
			}); err != nil {
			return err
		}
	}
	_, setErr := r.clients.Sandbox.SetSandboxFileSystems(ctx, connect.NewRequest(&phronv1.SetSandboxFileSystemsRequest{SandboxId: id, FileSystems: wanted}))
	if !wasRunning {
		return setErr
	}
	// Resumed also when the change was refused: the Sandbox was running before.
	resumeErr := r.resume(ctx, id)
	if setErr != nil {
		return setErr
	}
	return resumeErr
}

// resume resumes the Sandbox and waits until it runs. While a resume is under way it is PAUSED with no reason.
func (r *sandboxResource) resume(ctx context.Context, id string) error {
	if _, err := r.clients.Sandbox.ResumeSandbox(ctx, connect.NewRequest(&phronv1.ResumeSandboxRequest{SandboxId: id})); err != nil {
		return fmt.Errorf("resuming the Sandbox: %w", err)
	}
	_, err := awaitState(ctx, "the Sandbox to be running", sandboxTimeout,
		func(ctx context.Context) (*phronv1.Sandbox, error) { return getSandbox(ctx, r.clients, id) },
		func(sb *phronv1.Sandbox) (bool, error) {
			switch {
			case sb.GetState() == phronv1.SandboxState_SANDBOX_STATE_RUNNING:
				return true, nil
			case sb.GetState() == phronv1.SandboxState_SANDBOX_STATE_PAUSED &&
				sb.GetStateReason() == phronv1.SandboxStateReason_SANDBOX_STATE_REASON_NONE:
				return false, nil
			}
			why := enumWord("SANDBOX_STATE_REASON_", sb.GetStateReason().String())
			if id := sb.GetResumeRefusedByFileSystemId(); id != "" {
				why += ", Shared File System " + id
			}
			return false, fmt.Errorf("the Sandbox did not resume: it is %s (state reason: %s)",
				enumWord("SANDBOX_STATE_", sb.GetState().String()), why)
		})
	return err
}
