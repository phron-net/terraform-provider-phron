package provider

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"golang.org/x/oauth2"
)

// Timing knobs. They are variables so the unit tests can shrink them.
var (
	pollInterval     = 5 * time.Second
	retryDelay       = 2 * time.Second
	askAgainTimeout  = 10 * time.Second
	serverTimeout    = 20 * time.Minute
	storageTimeout   = 15 * time.Minute
	maxRetryAttempts = 4
)

// isAuthFailure reports whether the token endpoint refused the credentials.
// That is not a temporary outage, so it is never retried.
// An answer that is not an OAuth error (a gateway or tunnel page, a 5xx) has
// no error code and is an outage, which the caller may retry.
func isAuthFailure(err error) bool {
	var re *oauth2.RetrieveError
	return errors.As(err, &re) && re.ErrorCode != ""
}

func isNotFound(err error) bool {
	return err != nil && connect.CodeOf(err) == connect.CodeNotFound
}

// describe renders an API error with its Connect code, so a practitioner sees
// "failed_precondition: ..." and not only the message.
func describe(err error) string {
	var re *oauth2.RetrieveError
	if errors.As(err, &re) && isAuthFailure(err) {
		return fmt.Sprintf("the token endpoint refused the API client's credentials (%s). Check client_id and client_secret against the console's API clients page; a deleted client or a rotated secret is refused the same way.", re.ErrorCode)
	}
	var ce *connect.Error
	if errors.As(err, &ce) {
		return fmt.Sprintf("%s: %s", ce.Code(), ce.Message())
	}
	return err.Error()
}

func addErr(d *diag.Diagnostics, summary string, err error) {
	d.AddError(summary, describe(err))
}

// newRequestID returns a random UUID (version 4). A create call makes one and
// reuses it across its own retries, so a retry cannot create a second object.
func newRequestID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
}

// retryUnavailable runs f again while it fails with Unavailable (the code a
// Connect client infers from a gateway 429 or a dropped connection). Only
// calls that are idempotent may use it.
func retryUnavailable(ctx context.Context, f func() error) error {
	var err error
	for attempt := 0; attempt < maxRetryAttempts; attempt++ {
		err = f()
		if err == nil || isAuthFailure(err) || connect.CodeOf(err) != connect.CodeUnavailable {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(retryDelay * time.Duration(attempt+1)):
		}
	}
	return err
}

// unanswered reports whether err leaves open whether the call took effect: the connection, the deadline or the
// server failed, as opposed to a refusal of the request.
func unanswered(err error) bool {
	if err == nil || isAuthFailure(err) {
		return false
	}
	switch connect.CodeOf(err) {
	case connect.CodeUnavailable, connect.CodeDeadlineExceeded, connect.CodeCanceled, connect.CodeUnknown, connect.CodeInternal:
		return true
	}
	return false
}

// askAgain repeats a create that ended without an answer, to learn what it made. f must send the same request id, so
// that the repeat answers with what the first call created. It has a short context of its own: the first call may have
// ended because ctx did.
func askAgain(ctx context.Context, f func(ctx context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), askAgainTimeout)
	defer cancel()
	return retryUnavailable(ctx, func() error { return f(ctx) })
}

// addErrThen is addErr with a sentence after the error that says what to do about it.
func addErrThen(d *diag.Diagnostics, summary string, err error, then string) {
	d.AddError(summary, strings.TrimSuffix(describe(err), ".")+". "+then)
}

// workspaceWords names the Workspace a create was sent to.
func workspaceWords(id string) string {
	if id == "" {
		return "the default Workspace"
	}
	return "the Workspace " + id
}

// errWaitTimedOut is wrapped by the error pollUntil returns when its timeout passes.
var errWaitTimedOut = errors.New("timed out")

// pollUntil calls f every pollInterval until it reports done, fails, or the
// timeout passes. An Unavailable error from f is treated as "not yet".
func pollUntil(ctx context.Context, what string, timeout time.Duration, f func(ctx context.Context) (bool, error)) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		done, err := f(ctx)
		if err != nil && ctx.Err() != nil {
			// The call failed because the wait's own deadline passed: that is the timeout, not the call's error.
			return fmt.Errorf("%w waiting for %s", errWaitTimedOut, what)
		}
		if err != nil && (isAuthFailure(err) || connect.CodeOf(err) != connect.CodeUnavailable) {
			return err
		}
		if err == nil && done {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w waiting for %s", errWaitTimedOut, what)
		case <-time.After(pollInterval):
		}
	}
}

func setToStrings(ctx context.Context, s types.Set) ([]string, error) {
	if s.IsNull() || s.IsUnknown() {
		return nil, nil
	}
	var out []string
	if d := s.ElementsAs(ctx, &out, false); d.HasError() {
		return nil, fmt.Errorf("reading set: %s", d.Errors()[0].Detail())
	}
	return out, nil
}

func stringsToSet(in []string) types.Set {
	elems := make([]attr.Value, 0, len(in))
	for _, s := range in {
		elems = append(elems, types.StringValue(s))
	}
	return types.SetValueMust(types.StringType, elems)
}

// replaceUnlessImported replaces the resource when the attribute changes, except when the state holds no value for it:
// the API never returns some arguments (user_data), so an imported resource has none, and giving it its configured
// value must not replace it.
func replaceUnlessImported() planmodifier.String {
	return stringplanmodifier.RequiresReplaceIf(
		func(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
			resp.RequiresReplace = !req.StateValue.IsNull()
		},
		"Changing it replaces the resource, unless the state has no value (an imported resource).",
		"Changing it replaces the resource, unless the state has no value (an imported resource).",
	)
}

// replaceUnlessSameKey replaces the resource when the key text changes, ignoring surrounding whitespace. The API
// returns a key trimmed, while file("key.pub") ends in a newline: without this, importing a key and planning replaced it
// (and every Server in the plan that referenced it). A whitespace-only difference is an in-place update that changes
// nothing in the API.
func replaceUnlessSameKey() planmodifier.String {
	return stringplanmodifier.RequiresReplaceIf(
		func(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
			resp.RequiresReplace = !sameKeyText(req.StateValue.ValueString(), req.PlanValue.ValueString())
		},
		"Changing it replaces the resource, unless only whitespace around the key differs.",
		"Changing it replaces the resource, unless only whitespace around the key differs.",
	)
}

// sameKeyText reports whether two key texts differ at most by surrounding whitespace.
func sameKeyText(a, b string) bool { return strings.TrimSpace(a) == strings.TrimSpace(b) }
