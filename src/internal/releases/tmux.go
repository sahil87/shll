package releases

import (
	"strconv"
	"strings"
)

const (
	// TmuxMinMajor and TmuxMinMinor define the required tmux >= 3.8 floor.
	TmuxMinMajor = 3
	TmuxMinMinor = 8

	// TmuxReleaseTag is the pinned release tag on sahil87/shll holding the
	// static tmux 3.8a tarballs.
	TmuxReleaseTag     = "tmux-v3.8a"
	TmuxReleaseVersion = "3.8a"
	TmuxTarballPattern = "tmux-3.8a-{os}-{arch}.tar.gz"
	TmuxBinaryName     = "tmux"

	TmuxSourceSystem  = "system"
	TmuxSourceManaged = "shll-managed"
)

// TmuxSpec returns the release packaging spec for shll-managed tmux.
func TmuxSpec() ToolSpec {
	return ToolSpec{
		Name:           TmuxBinaryName,
		Repo:           "shll",
		Tag:            TmuxReleaseTag,
		Version:        TmuxReleaseVersion,
		TarballPattern: TmuxTarballPattern,
		Binaries:       []string{TmuxBinaryName},
		Symlinks:       []SymlinkSpec{{LinkName: TmuxBinaryName, TargetBin: TmuxBinaryName}},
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
