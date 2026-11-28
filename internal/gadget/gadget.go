// Package gadget creates, binds and removes the USB HID gadget through
// configfs (/sys/kernel/config/usb_gadget).
package gadget

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"ukvm/internal/udc"
)

const (
	configfsRoot = "/sys/kernel/config"
	gadgetRoot   = configfsRoot + "/usb_gadget"
	// Name of the gadget directory in configfs.
	Name = "ukvm"
)

// Function describes one HID function (one USB interface).
type Function struct {
	Name         string // configfs function name without "hid." prefix, e.g. "keyboard"
	Subclass     int    // 1 = boot interface
	Protocol     int    // 1 = keyboard, 2 = mouse (boot protocol)
	ReportLength int
	ReportDesc   []byte
}

// Gadget is a configured and bound USB gadget.
type Gadget struct {
	dir     string
	UDC     string
	Devices map[string]string // function name -> /dev/hidgN
}

// Setup creates the gadget with the given functions and binds it to udcName.
func Setup(udcName string, funcs []Function) (g *Gadget, err error) {
	if err := ensureConfigfs(); err != nil {
		return nil, err
	}
	dir := filepath.Join(gadgetRoot, Name)
	if err := checkUDCFree(udcName); err != nil {
		return nil, err
	}
	if _, err := os.Stat(dir); err == nil {
		// Left over from a previous run that did not exit cleanly.
		if err := remove(dir); err != nil {
			return nil, fmt.Errorf("removing stale gadget %s: %w", dir, err)
		}
	}
	g = &Gadget{dir: dir, UDC: udcName, Devices: map[string]string{}}
	defer func() {
		if err != nil {
			_ = remove(dir)
		}
	}()

	w := &writer{}
	w.mkdir(dir)
	w.write(dir, "idVendor", "0x1d6b")  // Linux Foundation
	w.write(dir, "idProduct", "0x0104") // Multifunction Composite Gadget
	w.write(dir, "bcdDevice", "0x0100")
	w.write(dir, "bcdUSB", "0x0200")
	w.write(dir, "bDeviceClass", "0x00") // class defined per interface
	// HID needs no SuperSpeed. Capping the speed keeps the controller from
	// waiting for a SuperSpeed link and matches real keyboards and mice.
	if _, err := os.Stat(filepath.Join(dir, "max_speed")); err == nil {
		w.write(dir, "max_speed", "high-speed")
	}
	w.mkdir(dir, "strings/0x409")
	w.write(dir, "strings/0x409/manufacturer", "ukvm")
	w.write(dir, "strings/0x409/product", "ukvm Keyboard and Mouse")
	w.write(dir, "strings/0x409/serialnumber", "ukvm0001")
	w.mkdir(dir, "configs/c.1")
	w.write(dir, "configs/c.1/MaxPower", "100")
	w.write(dir, "configs/c.1/bmAttributes", "0x80") // bus powered
	w.mkdir(dir, "configs/c.1/strings/0x409")
	w.write(dir, "configs/c.1/strings/0x409/configuration", "Keyboard and Mouse")
	for _, f := range funcs {
		fd := filepath.Join(dir, "functions", "hid."+f.Name)
		w.mkdir(fd)
		w.write(fd, "subclass", strconv.Itoa(f.Subclass))
		w.write(fd, "protocol", strconv.Itoa(f.Protocol))
		w.write(fd, "report_length", strconv.Itoa(f.ReportLength))
		w.writeBytes(filepath.Join(fd, "report_desc"), f.ReportDesc)
		// Like a real keyboard/mouse: interrupt IN only, output reports
		// (keyboard LEDs) arrive as SET_REPORT on the control endpoint.
		if _, err := os.Stat(filepath.Join(fd, "no_out_endpoint")); err == nil {
			w.write(fd, "no_out_endpoint", "1")
		}
		if w.err == nil {
			if err := os.Symlink(fd, filepath.Join(dir, "configs/c.1", "hid."+f.Name)); err != nil {
				w.err = err
			}
		}
	}
	if w.err != nil {
		return nil, fmt.Errorf("configuring gadget: %w", w.err)
	}
	if err := os.WriteFile(filepath.Join(dir, "UDC"), []byte(udcName), 0); err != nil {
		return nil, fmt.Errorf("binding gadget to %s: %w", udcName, err)
	}
	for _, f := range funcs {
		dev, err := devNode(filepath.Join(dir, "functions", "hid."+f.Name))
		if err != nil {
			return nil, fmt.Errorf("finding device node for hid.%s: %w", f.Name, err)
		}
		g.Devices[f.Name] = dev
	}
	return g, nil
}

// State returns the UDC state ("configured" once the host enumerated us).
func (g *Gadget) State() string { return udc.State(g.UDC) }

// Teardown unbinds the gadget from the UDC (the host sees an unplug) and
// removes it from configfs.
func (g *Gadget) Teardown() error { return remove(g.dir) }

type writer struct{ err error }

func (w *writer) mkdir(parts ...string) {
	if w.err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Join(parts...), 0o755); err != nil {
		w.err = err
	}
}

func (w *writer) write(dir, name, val string) {
	w.writeBytes(filepath.Join(dir, name), []byte(val))
}

func (w *writer) writeBytes(path string, b []byte) {
	if w.err != nil {
		return
	}
	if err := os.WriteFile(path, b, 0); err != nil {
		w.err = fmt.Errorf("%s: %w", path, err)
	}
}

func readTrim(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// ensureConfigfs mounts configfs and loads libcomposite if necessary.
func ensureConfigfs() error {
	if _, err := os.Stat(gadgetRoot); err == nil {
		return nil
	}
	if !isMounted(configfsRoot, "configfs") {
		if err := unix.Mount("none", configfsRoot, "configfs", 0, ""); err != nil {
			return fmt.Errorf("mounting configfs on %s: %w", configfsRoot, err)
		}
	}
	if _, err := os.Stat(gadgetRoot); err == nil {
		return nil
	}
	out, err := exec.Command("modprobe", "libcomposite").CombinedOutput()
	if _, statErr := os.Stat(gadgetRoot); statErr == nil {
		return nil
	}
	msg := strings.TrimSpace(string(out))
	if err != nil && msg == "" {
		msg = err.Error()
	}
	return fmt.Errorf("USB gadget configfs (%s) is not available; the kernel needs CONFIG_USB_CONFIGFS and CONFIG_USB_CONFIGFS_F_HID (modprobe libcomposite: %s)", gadgetRoot, msg)
}

func isMounted(dir, fstype string) bool {
	f, err := os.Open("/proc/mounts")
	if err != nil {
		return false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 3 && fields[1] == dir && fields[2] == fstype {
			return true
		}
	}
	return false
}

// checkUDCFree fails if another gadget is bound to the UDC.
func checkUDCFree(udcName string) error {
	entries, _ := os.ReadDir(gadgetRoot)
	for _, e := range entries {
		if e.Name() == Name {
			continue
		}
		if readTrim(filepath.Join(gadgetRoot, e.Name(), "UDC")) == udcName {
			return fmt.Errorf("USB device controller %s is in use by gadget %q (%s)", udcName, e.Name(), filepath.Join(gadgetRoot, e.Name()))
		}
	}
	return nil
}

// devNode finds /dev/hidgN for a function by its major:minor number.
func devNode(funcDir string) (string, error) {
	devNum := readTrim(filepath.Join(funcDir, "dev"))
	if devNum == "" {
		return "", errors.New("function has no device number")
	}
	var path string
	deadline := time.Now().Add(3 * time.Second)
	for {
		if path == "" {
			classes, _ := filepath.Glob("/sys/class/hidg/*/dev")
			for _, c := range classes {
				if readTrim(c) == devNum {
					path = "/dev/" + filepath.Base(filepath.Dir(c))
				}
			}
		}
		if path != "" {
			if _, err := os.Stat(path); err == nil {
				return path, nil
			}
		}
		if time.Now().After(deadline) {
			if path == "" {
				return "", fmt.Errorf("no /sys/class/hidg entry for device %s", devNum)
			}
			return "", fmt.Errorf("%s did not appear", path)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// remove unbinds and deletes a gadget directory tree. configfs requires
// removing symlinks and directories bottom-up; attribute files cannot be
// deleted and disappear with their directory.
func remove(dir string) error {
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if readTrim(filepath.Join(dir, "UDC")) != "" {
		if err := os.WriteFile(filepath.Join(dir, "UDC"), []byte("\n"), 0); err != nil {
			return fmt.Errorf("unbinding: %w", err)
		}
	}
	var errs []error
	rmdir := func(p string) {
		if err := unix.Rmdir(p); err != nil && !errors.Is(err, unix.ENOENT) {
			errs = append(errs, fmt.Errorf("rmdir %s: %w", p, err))
		}
	}
	configs, _ := filepath.Glob(filepath.Join(dir, "configs", "*"))
	for _, c := range configs {
		entries, _ := os.ReadDir(c)
		for _, e := range entries {
			if e.Type()&os.ModeSymlink != 0 {
				if err := os.Remove(filepath.Join(c, e.Name())); err != nil {
					errs = append(errs, err)
				}
			}
		}
		langs, _ := filepath.Glob(filepath.Join(c, "strings", "*"))
		for _, l := range langs {
			rmdir(l)
		}
		rmdir(c)
	}
	// os_desc may link to a config.
	if links, _ := os.ReadDir(filepath.Join(dir, "os_desc")); links != nil {
		for _, e := range links {
			if e.Type()&os.ModeSymlink != 0 {
				_ = os.Remove(filepath.Join(dir, "os_desc", e.Name()))
			}
		}
	}
	functions, _ := filepath.Glob(filepath.Join(dir, "functions", "*"))
	for _, f := range functions {
		rmdir(f)
	}
	langs, _ := filepath.Glob(filepath.Join(dir, "strings", "*"))
	for _, l := range langs {
		rmdir(l)
	}
	rmdir(dir)
	return errors.Join(errs...)
}
