//go:build !unix

package main

func syncOwnershipFromParent(_, _ string) {}
