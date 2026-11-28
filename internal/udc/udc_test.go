package udc

import (
	"os"
	"path/filepath"
	"testing"
)

func withUDCs(t *testing.T, names ...string) {
	t.Helper()
	dir := t.TempDir()
	for _, n := range names {
		if err := os.MkdirAll(filepath.Join(dir, n), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	old := ClassDir
	ClassDir = dir
	t.Cleanup(func() { ClassDir = old })
}

func TestSelectSkipsVirtual(t *testing.T) {
	withUDCs(t, "a2280000.usb", "usbip-vudc.0")
	if got, err := Select(""); err != nil || got != "a2280000.usb" {
		t.Fatalf("Select(\"\") = %q, %v", got, err)
	}
	if got, err := Select("usbip-vudc.0"); err != nil || got != "usbip-vudc.0" {
		t.Fatalf("explicit vudc: %q, %v", got, err)
	}
}

func TestSelectOnlyVirtualFails(t *testing.T) {
	withUDCs(t, "usbip-vudc.0")
	if _, err := Select(""); err == nil {
		t.Fatal("expected error when only a virtual UDC exists")
	}
}
