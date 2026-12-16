package releases

import (
	"strconv"
	"strings"
)

const (
	// TmuxMinMajor and TmuxMinMinor define the required tmux >= 3.8 floor.
	TmuxMinMajor = 3
	TmuxMinMinor = 8

	// TmuxRepo is the GitHub repository under sahil87 hosting custom tmux builds.
	TmuxRepo = "tmux"

	// TmuxReleaseTag and TmuxReleaseVersion define the fallback release on
	// sahil87/tmux used when GitHub Releases API resolution is unavailable.
	TmuxReleaseTag     = "v3.8a-hk1"
	TmuxReleaseVersion = "3.8a-hk1"
	TmuxTarballPattern = "tmux-{version}-{os}-{arch}.tar.gz"
	TmuxBinaryName     = "tmux"

	TmuxSourceSystem  = "system"
	TmuxSourceManaged = "shll-managed"
)

// TmuxSpec returns the release packaging spec for shll-managed tmux.
func TmuxSpec() ToolSpec {
	return ToolSpec{
		Name:            TmuxBinaryName,
		Repo:            TmuxRepo,
		FallbackTag:     TmuxReleaseTag,
		FallbackVersion: TmuxReleaseVersion,
		TarballPattern:  TmuxTarballPattern,
		Binaries:        []string{TmuxBinaryName},
		Symlinks:        []SymlinkSpec{{LinkName: TmuxBinaryName, TargetBin: TmuxBinaryName}},
	}
}

// ParseTmuxVersion parses `tmux -V` output (e.g. "tmux 3.8a\n", "tmux next-3.9")
// into the normalized version token and numeric major/minor components.
func ParseTmuxVersion(out string) (ver string, major, minor int, ok bool) {
	line := strings.TrimSpace(out)
	if nl := strings.IndexByte(line, '\n'); nl >= 0 {
		line = strings.TrimSpace(line[:nl])
	}
	fields := strings.Fields(line)
	if len(fields) < 2 || !strings.EqualFold(fields[0], TmuxBinaryName) {
		return "", 0, 0, false
	}
	ver = fields[1]
	numeric := strings.TrimPrefix(ver, "next-")
	parts := strings.Split(numeric, ".")
	maj, err := leadingInt(parts[0])
	if err != nil {
		return "", 0, 0, false
	}
	min := 0
	if len(parts) > 1 {
		min, err = leadingInt(parts[1])
		if err != nil {
			return "", 0, 0, false
		}
	}
	return ver, maj, min, true
}

// MeetsTmuxFloor reports whether (major, minor) satisfies tmux >= 3.8.
func MeetsTmuxFloor(major, minor int) bool {
	return major > TmuxMinMajor || (major == TmuxMinMajor && minor >= TmuxMinMinor)
}

// TmuxVersionMeetsFloor parses `tmux -V` output and reports the parsed version
// token and whether it satisfies tmux >= 3.8.
func TmuxVersionMeetsFloor(out string) (ver string, ok bool) {
	ver, major, minor, parsed := ParseTmuxVersion(out)
	if !parsed {
		return "", false
	}
	return ver, MeetsTmuxFloor(major, minor)
}

// TmuxSocketVersionMeetsFloor parses `tmux display-message -p '#{version}'`
// output (e.g. "3.5a\n", "3.8a\n") and reports the version token, whether it
// satisfies >= 3.8, and whether parsing succeeded.
func TmuxSocketVersionMeetsFloor(out string) (ver string, meets bool, parsed bool) {
	s := strings.TrimSpace(out)
	if s == "" {
		return "", false, false
	}
	if !strings.HasPrefix(strings.ToLower(s), TmuxBinaryName+" ") {
		s = TmuxBinaryName + " " + s
	}
	ver, major, minor, ok := ParseTmuxVersion(s)
	if !ok {
		return "", false, false
	}
	return ver, MeetsTmuxFloor(major, minor), true
}

func leadingInt(s string) (int, error) {
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0, strconv.ErrSyntax
	}
	return strconv.Atoi(s[:end])
}

type tmuxComparableVersion struct {
	major  int
	minor  int
	letter string
	hk     int
}

func parseTmuxComparableVersion(raw string) (tmuxComparableVersion, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return tmuxComparableVersion{}, false
	}
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "next-")

	base, hkStr, hasHK := strings.Cut(s, "-hk")
	hk := 0
	if hasHK {
		n, err := leadingInt(hkStr)
		if err != nil {
			return tmuxComparableVersion{}, false
		}
		hk = n
	}

	majStr, rest, hasDot := strings.Cut(base, ".")
	maj, err := strconv.Atoi(majStr)
	if err != nil {
		return tmuxComparableVersion{}, false
	}

	min := 0
	letter := ""
	if hasDot {
		end := 0
		for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
			end++
		}
		if end == 0 {
			return tmuxComparableVersion{}, false
		}
		min, err = strconv.Atoi(rest[:end])
		if err != nil {
			return tmuxComparableVersion{}, false
		}
		letter = rest[end:]
	}

	return tmuxComparableVersion{
		major:  maj,
		minor:  min,
		letter: letter,
		hk:     hk,
	}, true
}

// CompareTmuxVersion compares two tmux version strings formatted as
// <major>.<minor><letter>[-hk<N>] (with optional leading "v" or "next-"),
// returning -1 if a < b, 0 if a == b, and +1 if a > b.
func CompareTmuxVersion(a, b string) int {
	va, okA := parseTmuxComparableVersion(a)
	vb, okB := parseTmuxComparableVersion(b)
	switch {
	case !okA && !okB:
		return 0
	case !okA:
		return -1
	case !okB:
		return 1
	}
	if va.major != vb.major {
		if va.major < vb.major {
			return -1
		}
		return 1
	}
	if va.minor != vb.minor {
		if va.minor < vb.minor {
			return -1
		}
		return 1
	}
	if va.letter != vb.letter {
		if va.letter < vb.letter {
			return -1
		}
		return 1
	}
	if va.hk != vb.hk {
		if va.hk < vb.hk {
			return -1
		}
		return 1
	}
	return 0
}
