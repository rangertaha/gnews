// SPDX-License-Identifier: MIT

package newspaper

import "runtime/debug"

// version is injected for release builds via:
//
//	-ldflags "-X github.com/rangertaha/newspaper.version=v1.2.3"
//
// When empty (the common case for `go install` and source builds), Version
// derives a value from the build info instead.
var version string

// Version returns the library/CLI version, resolved in order of precedence:
//
//  1. the value injected at build time with -ldflags (release builds);
//  2. the module version from the build info, e.g. when installed with
//     `go install github.com/rangertaha/newspaper/cmd/newspaper@v1.2.3`;
//  3. a "dev" value annotated with the VCS revision when building from source.
func Version() string {
	if version != "" {
		return version
	}

	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return "dev"
	}
	if v := bi.Main.Version; v != "" && v != "(devel)" {
		return v
	}

	// Building from a checkout: annotate "dev" with the VCS revision if the
	// toolchain stamped one (go build does so by default from a git tree).
	var rev, dirty string
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			if s.Value == "true" {
				dirty = "-dirty"
			}
		}
	}
	if rev != "" {
		if len(rev) > 12 {
			rev = rev[:12]
		}
		return "dev-" + rev + dirty
	}
	return "dev"
}

// NamedUserAgent is the library's own User-Agent: its name and version
// and a link to it. It is sent with Config.UserAgent = UserAgentNamed, and
// robots.txt rules are always checked under it.
func NamedUserAgent() string {
	return "newspaper-go/" + Version() + " (+https://github.com/rangertaha/newspaper)"
}
