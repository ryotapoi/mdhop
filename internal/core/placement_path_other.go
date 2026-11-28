//go:build !darwin

package core

func placementDirectoryIgnoresCase(string) bool { return false }
