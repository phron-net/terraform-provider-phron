package provider

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
)

// The lifecycle of an API object, for every resource: wait until it settles, and delete it and wait until it is gone.
// A resource supplies how to read its object and what "settled" or "gone" means for it; the polling, the treatment of
// NotFound and Unavailable, and keeping the last answer live here.

// awaitState reads the object every pollInterval until settled reports it done or fails, or timeout passes. It returns
// the last answer also when the wait fails, so the caller can record what the API reported. An Unavailable read is
// "not yet"; any other read error, NotFound included, ends the wait.
func awaitState[T any](ctx context.Context, what string, timeout time.Duration, get func(context.Context) (T, error), settled func(T) (bool, error)) (T, error) {
	var last T
	err := pollUntil(ctx, what, timeout, func(ctx context.Context) (bool, error) {
		obj, err := get(ctx)
		if err != nil {
			return false, err
		}
		last = obj
		return settled(obj)
	})
	return last, err
}

// deleteUntilGone sends the delete and reads the object until it answers NotFound or gone reports it gone. NotFound
// from the delete means it was gone already. gone may end the wait with an error (a delete the API failed).
func deleteUntilGone[T any](ctx context.Context, what string, timeout time.Duration, del func(context.Context) error, get func(context.Context) (T, error), gone func(T) (bool, error)) error {
	if err := del(ctx); isNotFound(err) {
		return nil
	} else if err != nil {
		return err
	}
	return pollUntil(ctx, what, timeout, func(ctx context.Context) (bool, error) {
		obj, err := get(ctx)
		if isNotFound(err) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		return gone(obj)
	})
}

// errNotFound is the NotFound a get returns for an object a list no longer has, so the lifecycle treats it as gone.
func errNotFound(what string) error {
	return connect.NewError(connect.CodeNotFound, errors.New(what+" not found"))
}
