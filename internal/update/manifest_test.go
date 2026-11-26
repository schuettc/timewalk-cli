package update

import "testing"

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.18.0", "0.18.0", 0},
		{"0.18.0", "0.18.0-dev.2", 1},
		{"0.18.0-dev.2", "0.18.0", -1},
		{"0.18.0-dev.2", "0.18.0-dev.1", 1},
		{"0.18.0-dev.1", "0.18.0-dev.1", 0},
		{"0.19.0-dev.1", "0.18.0", 1},
		{"0.18.1", "0.18.0", 1},
		{"0.19.0", "0.18.9", 1},
		{"1.0.0", "0.99.99", 1},
		{"v0.18.0", "0.18.0", 0},
		{"0.1.0", "dev", 1}, // a local build is behind any release
	}
	for _, tc := range cases {
		if got := compareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("compareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestManifestURL(t *testing.T) {
	if got, want := manifestURL("https://get.timewalk.gg", "stable"), "https://get.timewalk.gg/latest.json"; got != want {
		t.Errorf("manifestURL(stable) = %q, want %q", got, want)
	}
	if got, want := manifestURL("https://get.timewalk.gg/", "dev"), "https://get.timewalk.gg/dev/latest.json"; got != want {
		t.Errorf("manifestURL(dev) = %q, want %q", got, want)
	}
}
