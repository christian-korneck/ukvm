//go:build linux

package main

import (
	"strings"
	"testing"

	"ukvm/internal/kvm"
)

func TestParseEscape(t *testing.T) {
	for _, ok := range []string{",", "k", "K", ".", "ü", "~"} {
		if _, err := parseEscape(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "ab", " ", "\t", "\x01"} {
		if _, err := parseEscape(bad); err == nil {
			t.Errorf("%q: expected error", bad)
		}
	}
}

func TestParseMode(t *testing.T) {
	if m, err := parseMode("relative"); err != nil || m != kvm.Relative {
		t.Fatal(m, err)
	}
	if m, err := parseMode("abs"); err != nil || m != kvm.Absolute {
		t.Fatal(m, err)
	}
	if _, err := parseMode("x"); err == nil {
		t.Fatal("expected error")
	}
}

func TestParseFlags(t *testing.T) {
	o, err := parseFlags([]string{"-d", "foo.usb", "--escape-key", "k", "-m", "relative", "-v"})
	if err != nil {
		t.Fatal(err)
	}
	if o.device != "foo.usb" || o.escapeKey != "k" || o.mouse != "relative" || !o.verbose {
		t.Fatalf("%+v", o)
	}
	o, err = parseFlags([]string{"--device=bar", "-e", "x", "--list"})
	if err != nil || o.device != "bar" || o.escapeKey != "x" || !o.list {
		t.Fatalf("%+v %v", o, err)
	}
	o, err = parseFlags(nil)
	if err != nil || o.escapeKey != "," || o.mouse != "absolute" {
		t.Fatalf("defaults: %+v %v", o, err)
	}
	if _, err := parseFlags([]string{"extra"}); err == nil {
		t.Fatal("expected error for positional argument")
	}
}

func TestNetworkInstructions(t *testing.T) {
	s := networkInstructions(',', "usbip-vudc.0")
	for _, want := range []string{"usbip attach -r ukvm -b usbip-vudc.0", "usbip port --stash", "Enter ~ ,", "usbip-win2",
		`reg add HKLM\SYSTEM\CurrentControlSet\Services\usbip2_ude\Parameters /v ReattachMaxDelay /t REG_DWORD /d 1 /f`} {
		if !strings.Contains(s, want) {
			t.Errorf("instructions lack %q:\n%s", want, s)
		}
	}
	if !strings.Contains(networkInstructions('k', "usbip-vudc.0"), "Enter ~ k") {
		t.Error("custom escape key not shown")
	}
}
