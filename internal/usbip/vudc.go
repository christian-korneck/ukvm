// Package usbip exports the HID gadget over the network with USB/IP: the
// gadget is bound to the kernel's software UDC (usbip-vudc) and a USB/IP
// client (e.g. usbip-win2 on Windows) attaches it as a USB device.
package usbip

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Name is the UDC/platform device name of the first usbip-vudc instance.
const Name = "usbip-vudc.0"

// Device status values of usbip_status (enum usbip_device_status).
const (
	StatusAvailable = 1
	StatusUsed      = 2
	StatusError     = 3
)

// VUDC gives access to the sysfs interface of a usbip-vudc instance.
type VUDC struct {
	SysRoot string // "/sys", or a test directory
	Name    string // e.g. "usbip-vudc.0"
}

// New returns the default instance.
func New() *VUDC { return &VUDC{SysRoot: "/sys", Name: Name} }

// PlatformDir is the platform device directory holding the usbip_* files.
func (v *VUDC) PlatformDir() string { return filepath.Join(v.SysRoot, "devices/platform", v.Name) }

func (v *VUDC) udcDir() string { return filepath.Join(v.SysRoot, "class/udc", v.Name) }

// EnsureLoaded loads the usbip-vudc module if its UDC does not exist yet.
func (v *VUDC) EnsureLoaded() error {
	if _, err := os.Stat(v.udcDir()); err == nil {
		return nil
	}
	out, err := exec.Command("modprobe", "usbip-vudc").CombinedOutput()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, statErr := os.Stat(v.udcDir()); statErr == nil {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	msg := strings.TrimSpace(string(out))
	if err != nil && msg == "" {
		msg = err.Error()
	}
	return fmt.Errorf("software UDC %s not available; the kernel needs CONFIG_USBIP_VUDC (modprobe usbip-vudc: %s)", v.Name, msg)
}

// Status returns the USB/IP device status (StatusAvailable, ...).
func (v *VUDC) Status() (int, error) {
	b, err := os.ReadFile(filepath.Join(v.PlatformDir(), "usbip_status"))
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(b)))
}

// DeviceDescriptor returns the gadget's USB device descriptor. It is only
// available while a gadget is bound.
func (v *VUDC) DeviceDescriptor() ([]byte, error) {
	b, err := os.ReadFile(filepath.Join(v.PlatformDir(), "dev_desc"))
	if err != nil {
		return nil, fmt.Errorf("reading device descriptor: %w", err)
	}
	if len(b) < 18 {
		return nil, errors.New("short device descriptor")
	}
	return b[:18], nil
}

// usbSpeed maps the kernel's speed names to enum usb_device_speed.
var usbSpeed = map[string]uint32{
	"low-speed": 1, "full-speed": 2, "high-speed": 3, "wireless": 4,
	"super-speed": 5, "super-speed-plus": 6,
}

// Speed returns the gadget speed as enum usb_device_speed; high speed if
// it is not known yet (usbip-vudc is a high-speed UDC).
func (v *VUDC) Speed() uint32 {
	b, err := os.ReadFile(filepath.Join(v.udcDir(), "current_speed"))
	if err == nil {
		if s, ok := usbSpeed[strings.TrimSpace(string(b))]; ok {
			return s
		}
	}
	return 3
}

// Export hands a connected TCP socket to the kernel, which from then on
// serves the USB/IP traffic on it.
func (v *VUDC) Export(fd uintptr) error {
	return os.WriteFile(filepath.Join(v.PlatformDir(), "usbip_sockfd"), fmt.Appendf(nil, "%d\n", fd), 0)
}

// Disconnect drops the current USB/IP connection, if any.
func (v *VUDC) Disconnect() error {
	if s, err := v.Status(); err != nil || s != StatusUsed {
		return err
	}
	return os.WriteFile(filepath.Join(v.PlatformDir(), "usbip_sockfd"), []byte("-1\n"), 0)
}
