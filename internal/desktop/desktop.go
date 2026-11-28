// Package desktop determines the size of the local desktop, which defines
// how far the pointer has to move to cross the remote screen in absolute
// mode.
package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Rect is a rectangle in desktop (logical pixel) coordinates.
type Rect struct{ X, Y, W, H int }

// Union returns the bounding box of the rectangles.
func Union(rs []Rect) Rect {
	if len(rs) == 0 {
		return Rect{}
	}
	x0, y0 := rs[0].X, rs[0].Y
	x1, y1 := rs[0].X+rs[0].W, rs[0].Y+rs[0].H
	for _, r := range rs[1:] {
		x0, y0 = min(x0, r.X), min(y0, r.Y)
		x1, y1 = max(x1, r.X+r.W), max(y1, r.Y+r.H)
	}
	return Rect{x0, y0, x1 - x0, y1 - y0}
}

// Size is a desktop size and where it was obtained.
type Size struct {
	W, H   int
	Source string
}

func (s Size) String() string { return fmt.Sprintf("%dx%d (%s)", s.W, s.H, s.Source) }

// ParseSize parses "WxH".
func ParseSize(s string) (Size, error) {
	ws, hs, ok := strings.Cut(strings.ToLower(s), "x")
	w, err1 := strconv.Atoi(ws)
	h, err2 := strconv.Atoi(hs)
	if !ok || err1 != nil || err2 != nil || w < 2 || h < 2 {
		return Size{}, fmt.Errorf("invalid desktop size %q (want WIDTHxHEIGHT, e.g. 2560x1440)", s)
	}
	return Size{W: w, H: h, Source: "--desktop"}, nil
}

// Detect returns the local desktop size: the logical layout from the
// Wayland compositor if one is reachable, otherwise the connected DRM
// outputs, otherwise 1920x1080.
func Detect() Size {
	for _, sock := range waylandSockets() {
		if r, err := waylandDesktop(sock); err == nil && r.W > 1 && r.H > 1 {
			return Size{W: r.W, H: r.H, Source: "wayland " + sock}
		}
	}
	if r, ok := drmDesktop("/sys/class/drm"); ok {
		return Size{W: r.W, H: r.H, Source: "DRM outputs"}
	}
	return Size{W: 1920, H: 1080, Source: "default"}
}

// waylandSockets lists candidate compositor sockets. sudo strips
// WAYLAND_DISPLAY/XDG_RUNTIME_DIR, so the invoking user's runtime dir is
// searched as well.
func waylandSockets() []string {
	var out []string
	add := func(p string) {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	if d := os.Getenv("WAYLAND_DISPLAY"); d != "" {
		if filepath.IsAbs(d) {
			add(d)
		} else if rt := os.Getenv("XDG_RUNTIME_DIR"); rt != "" {
			add(filepath.Join(rt, d))
		}
	}
	var dirs []string
	for _, env := range []string{"SUDO_UID", "PKEXEC_UID", "DOAS_UID"} {
		if uid := os.Getenv(env); uid != "" {
			dirs = append(dirs, filepath.Join("/run/user", uid))
		}
	}
	if rt := os.Getenv("XDG_RUNTIME_DIR"); rt != "" {
		dirs = append(dirs, rt)
	}
	if len(dirs) == 0 {
		all, _ := filepath.Glob("/run/user/*")
		dirs = append(dirs, all...)
	}
	for _, d := range dirs {
		m, _ := filepath.Glob(filepath.Join(d, "wayland-*"))
		sort.Strings(m)
		for _, p := range m {
			if !strings.HasSuffix(p, ".lock") {
				add(p)
			}
		}
	}
	return out
}

// drmDesktop lays out the preferred modes of connected DRM outputs side
// by side. This ignores compositor scaling and arrangement.
func drmDesktop(root string) (Rect, bool) {
	conns, _ := filepath.Glob(filepath.Join(root, "card*-*"))
	sort.Strings(conns)
	var rs []Rect
	x := 0
	for _, c := range conns {
		st, err := os.ReadFile(filepath.Join(c, "status"))
		if err != nil || strings.TrimSpace(string(st)) != "connected" {
			continue
		}
		modes, err := os.ReadFile(filepath.Join(c, "modes"))
		if err != nil {
			continue
		}
		first, _, _ := strings.Cut(strings.TrimSpace(string(modes)), "\n")
		ws, hs, ok := strings.Cut(first, "x")
		w, err1 := strconv.Atoi(ws)
		h, err2 := strconv.Atoi(strings.TrimRightFunc(hs, func(r rune) bool { return r < '0' || r > '9' }))
		if !ok || err1 != nil || err2 != nil || w <= 0 || h <= 0 {
			continue
		}
		rs = append(rs, Rect{X: x, Y: 0, W: w, H: h})
		x += w
	}
	if len(rs) == 0 {
		return Rect{}, false
	}
	return Union(rs), true
}
