//go:build integration && !windows

package api

import "testing"

func platformForms(t *testing.T, dir, file string) []string { return nil }

func platformCaseForms(p string) []string { return nil }

func junctionTo(t *testing.T, link, target string) bool { return false }
