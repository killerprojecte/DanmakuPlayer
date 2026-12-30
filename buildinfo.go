package main

import (
	"runtime/debug"
	"strings"
)

var (
	// Injected at build time via -ldflags "-X main.appVersion=... -X main.appCommit=...".
	appVersion = "0.1.0"
	appCommit  = ""
)

func buildLabel() string {
	return formatBuildLabel(appVersion, resolveBuildCommit(appCommit, readVCSInfo))
}

func resolveBuildCommit(explicit string, vcs func() (rev string, dirty bool)) string {
	if c := strings.TrimSpace(explicit); c != "" {
		return c
	}
	if vcs == nil {
		return ""
	}
	rev, dirty := vcs()
	rev = strings.TrimSpace(rev)
	if len(rev) > 7 {
		rev = rev[:7]
	}
	if rev != "" && dirty {
		rev += "-dirty"
	}
	return rev
}

func readVCSInfo() (string, bool) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "", false
	}
	var rev string
	var dirty bool
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	return rev, dirty
}

func formatBuildLabel(version, commit string) string {
	v := strings.TrimSpace(version)
	c := strings.TrimSpace(commit)
	if v != "" && !strings.HasPrefix(v, "v") && v != "dev" {
		v = "v" + v
	}
	if v == "" {
		v = "dev"
	}
	if c == "" {
		return v
	}
	return v + " · " + c
}
