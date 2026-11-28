package desktop

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUnion(t *testing.T) {
	got := Union([]Rect{{0, 0, 1728, 1080}, {1728, -200, 2560, 1440}})
	want := Rect{0, -200, 4288, 1440}
	if got != want {
		t.Fatalf("got %+v want %+v", got, want)
	}
}

func TestParseSize(t *testing.T) {
	s, err := ParseSize("2560x1440")
	if err != nil || s.W != 2560 || s.H != 1440 {
		t.Fatalf("got %+v %v", s, err)
	}
	for _, bad := range []string{"", "2560", "x1440", "0x0", "axb", "1x1"} {
		if _, err := ParseSize(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}

func TestDRMDesktop(t *testing.T) {
	root := t.TempDir()
	mk := func(name, status, modes string) {
		d := filepath.Join(root, name)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(d, "status"), []byte(status+"\n"), 0o644)
		os.WriteFile(filepath.Join(d, "modes"), []byte(modes), 0o644)
	}
	mk("card0-eDP-1", "connected", "3456x2160\n1920x1080\n")
	mk("card0-HDMI-A-1", "disconnected", "")
	mk("card0-DP-1", "connected", "2560x1440\n")
	r, ok := drmDesktop(root)
	if !ok || r.W != 3456+2560 || r.H != 2160 {
		t.Fatalf("got %+v %v", r, ok)
	}
}
