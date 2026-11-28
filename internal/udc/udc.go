// Package udc lists and selects USB Device Controllers (/sys/class/udc).
package udc

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ClassDir is where the kernel exposes UDCs.
var ClassDir = "/sys/class/udc"

// UDC describes one USB device controller.
type UDC struct {
	Name  string
	State string // e.g. "not attached", "configured", "suspended"
}

// List returns all UDCs sorted by name.
func List() ([]UDC, error) {
	entries, err := os.ReadDir(ClassDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []UDC
	for _, e := range entries {
		out = append(out, UDC{Name: e.Name(), State: State(e.Name())})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// State returns the current state of the named UDC ("" if unreadable).
func State(name string) string {
	b, err := os.ReadFile(filepath.Join(ClassDir, name, "state"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// IsVirtual reports whether name is a software UDC (usbip-vudc) rather
// than real hardware.
func IsVirtual(name string) bool { return strings.HasPrefix(name, "usbip-vudc") }

// Select returns name if it exists, or the first hardware UDC if name is
// empty. Virtual UDCs (usbip-vudc) are only used when named explicitly.
func Select(name string) (string, error) {
	list, err := List()
	if err != nil {
		return "", fmt.Errorf("listing %s: %w", ClassDir, err)
	}
	if name == "" {
		for _, u := range list {
			if !IsVirtual(u.Name) {
				return u.Name, nil
			}
		}
		return "", errors.New("no USB device controller found in " + ClassDir +
			" (the hardware or kernel does not support USB gadget mode, or a dual-role USB-C port" +
			" is currently in host role; replugging the cable can change the role)")
	}
	for _, u := range list {
		if u.Name == name {
			return name, nil
		}
	}
	names := make([]string, len(list))
	for i, u := range list {
		names[i] = u.Name
	}
	return "", fmt.Errorf("USB device controller %q not found (available: %s)", name, strings.Join(names, ", "))
}
