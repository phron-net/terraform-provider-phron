package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// How a create or an update ends, for every resource.

// saveState writes the model to the state after a create or an update. A value the API did not report stays unknown
// in the model; Terraform refuses unknown values after an apply, so each is saved as null ("not reported"), and the
// next refresh reads it.
func saveState(ctx context.Context, st *tfsdk.State, m any, diags *diag.Diagnostics) {
	diags.Append(st.Set(ctx, m)...)
	if diags.HasError() {
		return
	}
	raw, err := tftypes.Transform(st.Raw, func(_ *tftypes.AttributePath, v tftypes.Value) (tftypes.Value, error) {
		if !v.IsKnown() {
			return tftypes.NewValue(v.Type(), nil), nil
		}
		return v, nil
	})
	if err != nil {
		diags.AddError("Saving the state failed", err.Error())
		return
	}
	st.Raw = raw
}

// saveAfterFailedUpdate records an update that failed part of the way: the state takes what the API reports now, so
// the steps that went through are kept and the next plan shows the rest again. read refreshes a copy of the prior
// state, as Read does. When that read fails too, the state keeps the prior values (the framework's default).
func saveAfterFailedUpdate[M any](ctx context.Context, st *tfsdk.State, prior M, read func(context.Context, *M) error, diags *diag.Diagnostics) {
	now := prior
	if err := read(ctx, &now); err != nil {
		return
	}
	saveState(ctx, st, &now, diags)
}

// refreshWith turns a resource's doRead (which reports gone) into saveAfterFailedUpdate's read: an object that is gone
// is a failed read, so the prior state stays.
func refreshWith[M any](doRead func(context.Context, *M) (bool, error)) func(context.Context, *M) error {
	return func(ctx context.Context, m *M) error {
		gone, err := doRead(ctx, m)
		if err == nil && gone {
			return errNotFound("the object")
		}
		return err
	}
}
