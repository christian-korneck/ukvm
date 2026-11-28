//go:build linux

// ukvm turns this machine into a USB keyboard and mouse for the computer
// connected to its USB device controller (UDC): local keyboard and pointer
// input is grabbed and forwarded as USB HID reports. Enter ~ , (like ssh's
// Enter ~ .) ends the session.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"ukvm/internal/desktop"
	"ukvm/internal/gadget"
	"ukvm/internal/hid"
	"ukvm/internal/input"
	"ukvm/internal/kvm"
	"ukvm/internal/tbnet"
	"ukvm/internal/udc"
	"ukvm/internal/usbip"
	"ukvm/internal/xkb"
)

const usage = `Usage: ukvm [options]

Use this machine as USB keyboard and mouse for the computer connected to
its USB device controller (UDC). While ukvm runs, local keyboards and
pointing devices are grabbed and their input goes to the remote computer.

To exit, type Enter ~ , (Enter, tilde, comma), like ssh's Enter ~ .

Options:
  -l, --list              list USB device controllers and exit
  -d, --device UDC        USB device controller to use (default: first one)
  -e, --escape-key CHAR   last key of the escape sequence (default ",")
  -n, --network-tb        export keyboard/mouse over USB/IP on a Thunderbolt
                          network link instead of a USB device controller
                          (remote needs a USB/IP client, e.g. usbip-win2)
  -m, --mouse MODE        absolute: map the local desktop onto the remote
                          screen (default); relative: plain relative mouse
                          (use this for BIOS/UEFI setup screens)
      --desktop WxH       local desktop size for absolute mode
                          (default: detected)
      --layout L[:V]      local XKB keyboard layout used to recognize the
                          escape sequence, e.g. "de" or "us:intl"
                          (default: detected)
      --input PATHS       only grab these devices (comma separated
                          /dev/input/event* paths; default: all keyboards
                          and pointing devices)
  -v, --verbose           verbose output
  -h, --help              show this help

ukvm needs root (configfs and /dev/input), libinput and a kernel with USB
gadget support (CONFIG_USB_CONFIGFS_F_HID).
`

type options struct {
	list      bool
	device    string
	escapeKey string
	mouse     string
	desktop   string
	layout    string
	inputs    string
	verbose   bool
	network   bool
}

func parseFlags(args []string) (*options, error) {
	o := &options{}
	fs := flag.NewFlagSet("ukvm", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	fs.BoolVar(&o.list, "list", false, "")
	fs.BoolVar(&o.list, "l", false, "")
	fs.StringVar(&o.device, "device", "", "")
	fs.StringVar(&o.device, "d", "", "")
	fs.StringVar(&o.escapeKey, "escape-key", ",", "")
	fs.StringVar(&o.escapeKey, "e", ",", "")
	fs.StringVar(&o.mouse, "mouse", "absolute", "")
	fs.StringVar(&o.mouse, "m", "absolute", "")
	fs.StringVar(&o.desktop, "desktop", "", "")
	fs.StringVar(&o.layout, "layout", "", "")
	fs.StringVar(&o.inputs, "input", "", "")
	fs.BoolVar(&o.network, "network-tb", false, "")
	fs.BoolVar(&o.network, "n", false, "")
	fs.BoolVar(&o.verbose, "verbose", false, "")
	fs.BoolVar(&o.verbose, "v", false, "")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if fs.NArg() > 0 {
		return nil, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	return o, nil
}

func parseEscape(s string) (rune, error) {
	r, size := utf8.DecodeRuneInString(s)
	if s == "" || size != len(s) || r == utf8.RuneError || !unicode.IsPrint(r) || unicode.IsSpace(r) {
		return 0, fmt.Errorf("--escape-key must be a single printable character, got %q", s)
	}
	return r, nil
}

func parseMode(s string) (kvm.Mode, error) {
	switch strings.ToLower(s) {
	case "absolute", "abs", "a":
		return kvm.Absolute, nil
	case "relative", "rel", "r":
		return kvm.Relative, nil
	}
	return 0, fmt.Errorf("--mouse must be \"absolute\" or \"relative\", got %q", s)
}

func resolveInputs(s string) ([]string, error) {
	if s == "" {
		return nil, nil
	}
	var out []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		r, err := filepath.EvalSymlinks(p)
		if err != nil {
			return nil, fmt.Errorf("--input: %w", err)
		}
		out = append(out, r)
	}
	return out, nil
}

func logf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "ukvm: "+format+"\n", args...)
}

func main() { os.Exit(run(os.Args[1:])) }

func run(args []string) int {
	o, err := parseFlags(args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		logf("%v (see --help)", err)
		return 2
	}
	if o.list {
		return listUDCs()
	}
	if err := runKVM(o); err != nil {
		logf("error: %v", err)
		return 1
	}
	return 0
}

func listUDCs() int {
	list, err := udc.List()
	if err != nil {
		logf("error: %v", err)
		return 1
	}
	if len(list) == 0 {
		logf("no USB device controllers found in %s", udc.ClassDir)
		return 1
	}
	for _, u := range list {
		fmt.Printf("%s\t%s\n", u.Name, u.State)
	}
	return 0
}

func functions() []gadget.Function {
	return []gadget.Function{
		{Name: "keyboard", Subclass: 1, Protocol: 1, ReportLength: hid.KeyboardReportLen, ReportDesc: hid.KeyboardDesc},
		{Name: "mouse", Subclass: 1, Protocol: 2, ReportLength: hid.MouseReportLen, ReportDesc: hid.MouseDesc},
		{Name: "absolute", Subclass: 0, Protocol: 0, ReportLength: hid.AbsReportLen, ReportDesc: hid.AbsDesc},
		{Name: "consumer", Subclass: 0, Protocol: 0, ReportLength: hid.ConsumerReportLen, ReportDesc: hid.ConsumerDesc},
	}
}

func runKVM(o *options) error {
	esc, err := parseEscape(o.escapeKey)
	if err != nil {
		return err
	}
	mode, err := parseMode(o.mouse)
	if err != nil {
		return err
	}
	var size desktop.Size
	if o.desktop != "" {
		if size, err = desktop.ParseSize(o.desktop); err != nil {
			return err
		}
	}
	if os.Geteuid() != 0 {
		return errors.New("ukvm must run as root (it configures the USB gadget in configfs and grabs /dev/input devices); try: sudo ukvm")
	}
	only, err := resolveInputs(o.inputs)
	if err != nil {
		return err
	}
	var debugf func(string, ...any)
	if o.verbose {
		debugf = logf
	}
	if err := input.Load(); err != nil {
		return err
	}
	var vudc *usbip.VUDC
	var udcName string
	if o.network {
		if o.device != "" {
			return errors.New("--device cannot be combined with --network-tb")
		}
		vudc = usbip.New()
		if err := vudc.EnsureLoaded(); err != nil {
			return err
		}
		udcName = vudc.Name
	} else if udcName, err = udc.Select(o.device); err != nil {
		return err
	}

	names := xkb.DetectNames(o.layout)
	km, err := xkb.New(names)
	if err != nil {
		logf("warning: %v", err)
	} else if debugf != nil {
		debugf("local keyboard layout: %s (from %s)", names, names.Source)
	}
	defer km.Close()

	if mode == kvm.Absolute {
		if size.W == 0 {
			size = desktop.Detect()
		}
		if debugf != nil {
			debugf("local desktop: %v", size)
		}
	}

	g, err := gadget.Setup(udcName, functions())
	if err != nil {
		return err
	}
	defer func() {
		if err := g.Teardown(); err != nil {
			logf("warning: removing USB gadget: %v", err)
		}
	}()

	writers := map[string]*hid.Writer{}
	for _, f := range functions() {
		w, err := hid.OpenWriter(f.Name, g.Devices[f.Name], logf)
		if err != nil {
			return err
		}
		defer w.Close()
		writers[f.Name] = w
	}
	go writers["keyboard"].ReadLoop(func(b []byte) {
		if debugf != nil && len(b) > 0 {
			debugf("host LEDs: num=%v caps=%v scroll=%v", b[0]&1 != 0, b[0]&2 != 0, b[0]&4 != 0)
		}
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	go func() {
		select {
		case s := <-sigs:
			logf("%v received, exiting", s)
			cancel()
		case <-ctx.Done():
		}
	}()

	var hint <-chan time.Time
	if o.network {
		fmt.Fprint(os.Stderr, networkInstructions(esc, vudc.Name))
		stop, err := startNetwork(ctx, vudc)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		defer stop()
		logf("waiting for a USB/IP client to attach (Ctrl+C aborts)")
	} else {
		logf("USB keyboard/mouse attached to %s, waiting for the host to enumerate it (Ctrl+C aborts)", udcName)
		hint = time.After(10 * time.Second)
	}
	tick := time.NewTicker(100 * time.Millisecond)
	for g.State() != "configured" {
		select {
		case <-ctx.Done():
			tick.Stop()
			return nil
		case <-hint:
			logf("still waiting; if the cable is connected, unplug it and plug it back in (some USB-C ports only detect a device on a fresh plug)")
		case <-tick.C:
		}
	}
	tick.Stop()

	in, err := input.New(input.Options{Only: only, Logf: logf, Debugf: debugf})
	if err != nil {
		return err
	}
	k := kvm.New(kvm.Config{Mode: mode, Desktop: size, Escape: esc, Debugf: debugf}, kvm.Devices{
		Keyboard: writers["keyboard"], Mouse: writers["mouse"],
		Abs: writers["absolute"], Consumer: writers["consumer"],
	}, km)

	logf("connected (%s mouse): keyboard and mouse input now goes to the remote host", mode)
	logf("to exit type: Enter ~ %c", esc)

	stopped := make(chan struct{})
	defer close(stopped)
	go func() {
		select {
		case <-ctx.Done():
			in.Stop()
		case <-stopped:
		}
	}()
	go func() {
		last := "configured"
		t := time.NewTicker(500 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-stopped:
				return
			case <-t.C:
				if s := g.State(); s != last {
					logf("host connection: %s", s)
					last = s
				}
			}
		}
	}()

	escaped := false
	runErr := in.Run(func(ev input.Event) bool {
		if k.Handle(ev) {
			escaped = true
			return true
		}
		return false
	})
	k.ReleaseAll()
	for _, w := range writers {
		w.Flush(300 * time.Millisecond)
	}
	in.Close(2 * time.Second)
	if escaped {
		logf("escape sequence received, disconnecting")
	}
	return runErr
}

// networkInstructions explains what to do on the other computer in
// Thunderbolt network mode.
func networkInstructions(esc rune, busid string) string {
	return fmt.Sprintf(`
Thunderbolt network mode (USB/IP)
  1. Connect both computers with a Thunderbolt cable.
  2. On the Windows PC, install usbip-win2 once:
       https://github.com/vadimgrn/usbip-win2/releases
  3. On the Windows PC, in an administrator terminal, run once:
       usbip attach -r %[1]s -b %[2]s
       usbip port --stash
     Afterwards Windows re-attaches automatically whenever ukvm runs.
  Optional (to reduce the connection wait time), on the Windows PC in an
  administrator terminal:
       reg add HKLM\SYSTEM\CurrentControlSet\Services\usbip2_ude\Parameters /v ReattachFirstDelay /t REG_DWORD /d 1 /f
       reg add HKLM\SYSTEM\CurrentControlSet\Services\usbip2_ude\Parameters /v ReattachMaxDelay /t REG_DWORD /d 1 /f
       reg add HKLM\SYSTEM\CurrentControlSet\Services\usbip2_ude\Parameters /v ReattachMaxAttempts /t REG_DWORD /d 4294967295 /f
     then disable and re-enable "USBip 3.X Emulated Host Controller" in
     Device Manager (or reboot).
  To exit ukvm: Enter ~ %[3]c
  Not supported: macOS (no USB/IP client), BIOS/UEFI setup screens.

`, netName, busid, esc)
}

// netName is the name ukvm answers to on the Thunderbolt link (LLMNR, and
// mDNS as netName+".local").
const netName = "ukvm"

// startNetwork waits for the Thunderbolt network link and serves the gadget
// (bound to usbip-vudc) over USB/IP on it. The returned function stops the
// server, drops a connected client and undoes the network setup.
func startNetwork(ctx context.Context, vudc *usbip.VUDC) (func(), error) {
	link, err := tbnet.Wait(ctx, logf)
	if err != nil {
		return nil, err
	}
	ln, err := link.Listen(usbip.Port)
	if err != nil {
		_ = link.Close()
		return nil, fmt.Errorf("listening on %s:%d: %w", link.IP, usbip.Port, err)
	}
	srvCtx, srvCancel := context.WithCancel(ctx)
	done := make(chan struct{})
	srv := &usbip.Server{V: vudc, Logf: logf}
	go func() {
		defer close(done)
		if err := srv.Serve(srvCtx, ln); err != nil {
			logf("USB/IP server: %v", err)
		}
	}()
	go func() {
		if err := link.ServeNames(srvCtx, netName, logf); err != nil {
			logf("warning: name resolution for %q unavailable (%v); use the address %s", netName, err, link.IP)
		}
	}()
	logf("Thunderbolt network: %s %s (name %q), exporting %s on port %d", link.Name, link.IP, netName, vudc.Name, usbip.Port)
	logf("if the name %q doesn't resolve on Windows, use: usbip attach -r %s -b %s", netName, link.IP, vudc.Name)
	return func() {
		if err := vudc.Disconnect(); err != nil {
			logf("warning: disconnecting USB/IP client: %v", err)
		}
		srvCancel()
		<-done
		if err := link.Close(); err != nil {
			logf("warning: removing address from %s: %v", link.Name, err)
		}
	}, nil
}
