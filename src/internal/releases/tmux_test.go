package releases

import "testing"

func TestParseTmuxVersion_And_Floor(t *testing.T) {
	cases := []struct {
		out       string
		wantVer   string
		wantFloor bool
		wantOK    bool
	}{
		{"tmux 3.8\n", "3.8", true, true},
		{"tmux 3.8a\n", "3.8a", true, true},
		{"tmux 3.8a-hk1\n", "3.8a-hk1", true, true},
		{"tmux 3.8a-hk2\n", "3.8a-hk2", true, true},
		{"tmux 3.9\n", "3.9", true, true},
		{"tmux 3.10\n", "3.10", true, true},
		{"tmux 4.0\n", "4.0", true, true},
		{"tmux next-3.9\n", "next-3.9", true, true},
		{"tmux 3.7\n", "3.7", false, true},
		{"tmux 3.4\n", "3.4", false, true},
		{"tmux 3.3a\n", "3.3a", false, true},
		{"tmux 2.9a\n", "2.9a", false, true},
		{"", "", false, false},
		{"not tmux 3.8", "", false, false},
		{"tmux unknown", "", false, false},
	}
	for _, tc := range cases {
		ver, ok := TmuxVersionMeetsFloor(tc.out)
		gotVer, _, _, parsed := ParseTmuxVersion(tc.out)
		if parsed != tc.wantOK {
			t.Errorf("ParseTmuxVersion(%q) ok = %v, want %v", tc.out, parsed, tc.wantOK)
		}
		if gotVer != tc.wantVer {
			t.Errorf("ParseTmuxVersion(%q) ver = %q, want %q", tc.out, gotVer, tc.wantVer)
		}
		if ver != tc.wantVer && tc.wantOK {
			t.Errorf("TmuxVersionMeetsFloor(%q) ver = %q, want %q", tc.out, ver, tc.wantVer)
		}
		if ok != tc.wantFloor {
			t.Errorf("TmuxVersionMeetsFloor(%q) floor = %v, want %v", tc.out, ok, tc.wantFloor)
		}
	}
}

func TestTmuxSocketVersionMeetsFloor(t *testing.T) {
	cases := []struct {
		out        string
		wantVer    string
		wantMeets  bool
		wantParsed bool
	}{
		{"3.8a-hk1\n", "3.8a-hk1", true, true},
		{"3.8a\n", "3.8a", true, true},
		{"3.8\n", "3.8", true, true},
		{"3.5a\n", "3.5a", false, true},
		{"3.3a\n", "3.3a", false, true},
		{"next-3.9\n", "next-3.9", true, true},
		{"", "", false, false},
		{"bad", "", false, false},
	}
	for _, tc := range cases {
		ver, meets, parsed := TmuxSocketVersionMeetsFloor(tc.out)
		if parsed != tc.wantParsed || meets != tc.wantMeets || ver != tc.wantVer {
			t.Errorf("TmuxSocketVersionMeetsFloor(%q) = (%q, %v, %v), want (%q, %v, %v)",
				tc.out, ver, meets, parsed, tc.wantVer, tc.wantMeets, tc.wantParsed)
		}
	}
}

func TestCompareTmuxVersion(t *testing.T) {
	ordered := []string{
		"3.7",
		"3.8",
		"3.8a",
		"3.8a-hk1",
		"3.8a-hk2",
		"3.8a-hk10",
		"3.8b-hk1",
		"3.9-hk1",
	}
	for i := 0; i < len(ordered); i++ {
		if got := CompareTmuxVersion(ordered[i], ordered[i]); got != 0 {
			t.Errorf("CompareTmuxVersion(%q, %q) = %d, want 0", ordered[i], ordered[i], got)
		}
		for j := i + 1; j < len(ordered); j++ {
			if got := CompareTmuxVersion(ordered[i], ordered[j]); got != -1 {
				t.Errorf("CompareTmuxVersion(%q, %q) = %d, want -1", ordered[i], ordered[j], got)
			}
			if got := CompareTmuxVersion(ordered[j], ordered[i]); got != 1 {
				t.Errorf("CompareTmuxVersion(%q, %q) = %d, want 1", ordered[j], ordered[i], got)
			}
		}
	}

	equalPairs := [][2]string{
		{"v3.8a-hk1", "3.8a-hk1"},
		{"next-3.9", "3.9"},
		{" 3.8a-hk2 ", "v3.8a-hk2"},
		{"", ""},
	}
	for _, pair := range equalPairs {
		if got := CompareTmuxVersion(pair[0], pair[1]); got != 0 {
			t.Errorf("CompareTmuxVersion(%q, %q) = %d, want 0", pair[0], pair[1], got)
		}
	}
	if got := CompareTmuxVersion("3.8a-hk1", ""); got != 1 {
		t.Errorf("CompareTmuxVersion(3.8a-hk1, '') = %d, want 1", got)
	}
	if got := CompareTmuxVersion("", "3.8a-hk1"); got != -1 {
		t.Errorf("CompareTmuxVersion('', 3.8a-hk1) = %d, want -1", got)
	}
}

func TestTmuxSpec(t *testing.T) {
	spec := TmuxSpec()
	if spec.Name != "tmux" {
		t.Errorf("Name = %q, want tmux", spec.Name)
	}
	if spec.Repo != "tmux" {
		t.Errorf("Repo = %q, want tmux", spec.Repo)
	}
	if spec.Tag != "" {
		t.Errorf("Tag = %q, want empty (uses /releases/latest)", spec.Tag)
	}
	if spec.FallbackTag != "v3.8a-hk1" {
		t.Errorf("FallbackTag = %q, want v3.8a-hk1", spec.FallbackTag)
	}
	if spec.FallbackVersion != "3.8a-hk1" {
		t.Errorf("FallbackVersion = %q, want 3.8a-hk1", spec.FallbackVersion)
	}
	if spec.TarballPattern != "tmux-{version}-{os}-{arch}.tar.gz" {
		t.Errorf("TarballPattern = %q, want tmux-{version}-{os}-{arch}.tar.gz", spec.TarballPattern)
	}
}
