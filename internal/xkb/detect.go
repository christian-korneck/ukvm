package xkb

import (
	"bufio"
	"os"
	"regexp"
	"strings"
)

// DetectNames determines the local keyboard layout. Order: the override
// ("layout" or "layout:variant"), the XKB_DEFAULT_* environment variables,
// the system configuration (systemd-localed, Debian), then "us".
func DetectNames(override string) Names {
	if override != "" {
		layout, variant, _ := strings.Cut(override, ":")
		return Names{Layout: layout, Variant: variant, Source: "--layout"}
	}
	if l := os.Getenv("XKB_DEFAULT_LAYOUT"); l != "" {
		return Names{
			Layout:  l,
			Variant: os.Getenv("XKB_DEFAULT_VARIANT"),
			Model:   os.Getenv("XKB_DEFAULT_MODEL"),
			Options: os.Getenv("XKB_DEFAULT_OPTIONS"),
			Source:  "XKB_DEFAULT_LAYOUT",
		}
	}
	for _, p := range []string{"/etc/vconsole.conf", "/etc/default/keyboard"} {
		if n, ok := parseShellVars(p); ok {
			return n
		}
	}
	if n, ok := parseXorgConf("/etc/X11/xorg.conf.d/00-keyboard.conf"); ok {
		return n
	}
	return Names{Layout: "us", Source: "default"}
}

// parseShellVars reads XKBLAYOUT=... style files.
func parseShellVars(path string) (Names, bool) {
	f, err := os.Open(path)
	if err != nil {
		return Names{}, false
	}
	defer f.Close()
	vars := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		vars[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
	}
	if vars["XKBLAYOUT"] == "" {
		return Names{}, false
	}
	return Names{
		Layout:  vars["XKBLAYOUT"],
		Variant: vars["XKBVARIANT"],
		Model:   vars["XKBMODEL"],
		Options: vars["XKBOPTIONS"],
		Source:  path,
	}, true
}

var xorgOption = regexp.MustCompile(`(?i)^\s*Option\s+"(Xkb\w+)"\s+"([^"]*)"`)

// parseXorgConf reads the Option "XkbLayout" "us" lines of an xorg.conf
// snippet.
func parseXorgConf(path string) (Names, bool) {
	f, err := os.Open(path)
	if err != nil {
		return Names{}, false
	}
	defer f.Close()
	var n Names
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		m := xorgOption.FindStringSubmatch(sc.Text())
		if m == nil {
			continue
		}
		switch strings.ToLower(m[1]) {
		case "xkblayout":
			n.Layout = m[2]
		case "xkbvariant":
			n.Variant = m[2]
		case "xkbmodel":
			n.Model = m[2]
		case "xkboptions":
			n.Options = m[2]
		}
	}
	if n.Layout == "" {
		return Names{}, false
	}
	n.Source = path
	return n, true
}
