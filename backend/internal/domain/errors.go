package domain

import "errors"

// Sentinel domain errors shared across storage, scheduler, and API layers.
var (
	ErrNotFound            = errors.New("not found")
	ErrVersionConflict     = errors.New("version conflict")
	ErrInvalidPolicy       = errors.New("invalid policy")
	ErrMergeConflict       = errors.New("merge conflict")
	ErrPermissionDenied    = errors.New("permission denied")
	ErrProtectionBlocked   = errors.New("branch protection blocked merge")
	ErrMergeOutcomeUnknown = errors.New("merge outcome unknown")
	ErrHeadDrift           = errors.New("pull request head sha drifted")
	ErrActiveHeadExists    = errors.New("active head already exists for repository branch")
	ErrAlreadyQueued       = errors.New("pull request is already in the merge queue")
	ErrPRNotOpen           = errors.New("pull request is not open")
	ErrUnauthorized        = errors.New("unauthorized")
	ErrForbidden           = errors.New("forbidden")
	ErrTokenReused         = errors.New("refresh token reuse detected")
	ErrLastAdmin           = errors.New("cannot disable or demote the last active administrator")
)
