package main

import "testing"

func TestFormatBuildLabel(t *testing.T) {
	cases := []struct {
		name            string
		version, commit string
		want            string
	}{
		{"semver and hash", "0.1.0", "88a2e53", "v0.1.0 · 88a2e53"},
		{"prefixed semver and dirty", "v1.2.3", "88a2e53-dirty", "v1.2.3 · 88a2e53-dirty"},
		{"dev with hash", "dev", "abc1234", "dev · abc1234"},
		{"version only", "0.1.0", "", "v0.1.0"},
		{"empty version", "", "abc1234", "dev · abc1234"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatBuildLabel(tc.version, tc.commit); got != tc.want {
				t.Fatalf("formatBuildLabel(%q, %q) = %q, want %q", tc.version, tc.commit, got, tc.want)
			}
		})
	}
}

func TestResolveBuildCommit(t *testing.T) {
	if got := resolveBuildCommit("deadbeef", func() (string, bool) { return "1234567890", true }); got != "deadbeef" {
		t.Fatalf("expected explicit commit to win, got %q", got)
	}
	if got := resolveBuildCommit("", func() (string, bool) { return "88a2e53123456789", true }); got != "88a2e53-dirty" {
		t.Fatalf("expected shortened dirty vcs hash, got %q", got)
	}
	if got := resolveBuildCommit("", func() (string, bool) { return "88a2e53123456789", false }); got != "88a2e53" {
		t.Fatalf("expected shortened clean vcs hash, got %q", got)
	}
	if got := resolveBuildCommit("", func() (string, bool) { return "", false }); got != "" {
		t.Fatalf("expected empty commit when vcs unavailable, got %q", got)
	}
}
