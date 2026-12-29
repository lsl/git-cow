package cow

import (
	"regexp"
	"runtime/debug"
	"strings"
)

// pseudo matches the commit time and hash in the version Go gives a module that
// was installed at a commit, such as v0.0.0-20261229093338-c64aea87203a.
var pseudo = regexp.MustCompile(`(\d{8})(\d{6})-([0-9a-f]{7})[0-9a-f]{5}`)

// buildVersion names a build after the commit it came from: its UTC time and
// short hash, 20261229.093338-c64aea8, with -dirty for uncommitted changes. The
// Makefile gives a Homebrew build the same name, so nobody ever types a version
// and builds order by time.
func buildVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	setting := map[string]string{}
	for _, s := range info.Settings {
		setting[s.Key] = s.Value
	}
	// Built in a checkout: Go records the commit itself.
	if hash := setting["vcs.revision"]; len(hash) >= 7 {
		time := strings.NewReplacer("-", "", ":", "", "T", ".", "Z", "").Replace(setting["vcs.time"])
		v := time + "-" + hash[:7]
		if setting["vcs.modified"] == "true" {
			v += "-dirty"
		}
		return v
	}
	// Built by 'go install ...@main': only the module version says.
	if m := pseudo.FindStringSubmatch(info.Main.Version); m != nil {
		return m[1] + "." + m[2] + "-" + m[3]
	}
	return info.Main.Version
}
