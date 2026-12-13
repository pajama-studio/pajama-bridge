//go:build !darwin && !windows

package main

func localApplications(string) []string { return nil }
