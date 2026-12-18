package domain

import "errors"

var (
	ErrNotFound          = errors.New("not found")
	ErrVersionConflict   = errors.New("version conflict")
	ErrInvalidPolicy     = errors.New("invalid policy")
	ErrMergeConflict     = errors.New("merge conflict")
	ErrPermissionDenied  = errors.New("permission denied")
	ErrProtectionBlocked = errors.New("branch protection blocked merge")
	ErrHeadDrift         = errors.New("pull request head sha drifted")
	ErrActiveHeadExists  = errors.New("active head already exists for repository branch")
	ErrUnauthorized      = errors.New("unauthorized")
)
