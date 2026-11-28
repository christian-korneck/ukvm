// Package input reads keyboards and pointing devices through libinput and
// grabs them exclusively (EVIOCGRAB), so their events go only to ukvm and
// not to the local desktop.
package input

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
)

// Kind is the type of an Event.
type Kind int

const (
	KindKey       Kind = iota // key press/release (Code, Pressed)
	KindMotion                // relative motion (DX/DY, UDX/UDY)
	KindMotionAbs             // absolute motion (AbsX/AbsY in 0..1)
	KindButton                // pointer button (Code, Pressed)
	KindScroll                // scrolling (V/H, Source)
)

// ScrollSource tells how V/H of a scroll event are scaled.
type ScrollSource int

const (
	ScrollWheel      ScrollSource = iota // V/H in v120 units (120 = one notch)
	ScrollFinger                         // touchpad, libinput scroll units
	ScrollContinuous                     // e.g. button scrolling, libinput units
)

// Event is a simplified libinput event.
type Event struct {
	Kind       Kind
	Code       uint16
	Pressed    bool
	DX, DY     float64 // accelerated motion
	UDX, UDY   float64 // unaccelerated motion
	Touchpad   bool    // motion comes from a touchpad
	AbsX, AbsY float64
	Source     ScrollSource
	V, H       float64 // scroll amounts; positive = down / right
}

// Options configures device selection and logging.
type Options struct {
	// Only, if non-empty, limits grabbing to these /dev/input/eventN paths.
	Only []string
	// Logf prints user-facing messages; Debugf (may be nil) verbose ones.
	Logf, Debugf func(format string, args ...any)
}

type device struct {
	path, name   string
	fd           int
	keyboard     bool
	touchpad     bool
	wanted       bool
	grabbed      bool
	pendingSince time.Time
	waitLogged   bool
}

// Context is a libinput context that grabs keyboards and pointers.
type Context struct {
	li, udev uintptr
	iface    *liInterface
	opts     Options
	fds      map[string]int      // path -> fd opened by open_restricted
	devs     map[uintptr]*device // libinput_device* -> device
	wake     int                 // eventfd to interrupt poll
	stop     atomic.Bool
}

// grabTimeout bounds how long a device may have keys held before it is
// grabbed anyway.
const grabTimeout = 5 * time.Second

// New creates the libinput context on seat0. Devices are grabbed while
// Run dispatches events.
func New(opts Options) (*Context, error) {
	if err := Load(); err != nil {
		return nil, err
	}
	if current != nil {
		return nil, errors.New("input: only one context per process")
	}
	if opts.Logf == nil {
		opts.Logf = func(string, ...any) {}
	}
	wake, err := unix.Eventfd(0, unix.EFD_CLOEXEC|unix.EFD_NONBLOCK)
	if err != nil {
		return nil, fmt.Errorf("eventfd: %w", err)
	}
	c := &Context{
		opts: opts,
		fds:  map[string]int{},
		devs: map[uintptr]*device{},
		wake: wake,
		iface: &liInterface{
			openRestricted:  cbOpen,
			closeRestricted: cbClose,
		},
	}
	current = c
	c.udev = udevNew()
	if c.udev == 0 {
		c.cleanup()
		return nil, errors.New("udev_new failed")
	}
	c.li = liUdevCreateContext(c.iface, 0, c.udev)
	if c.li == 0 {
		c.cleanup()
		return nil, errors.New("libinput_udev_create_context failed")
	}
	liLogSetHandler(c.li, cbLog)
	if opts.Debugf != nil {
		liLogSetPriority(c.li, logPriorityInfo)
	} else {
		liLogSetPriority(c.li, logPriorityError)
	}
	if liUdevAssignSeat(c.li, "seat0") != 0 {
		c.cleanup()
		return nil, errors.New("libinput: cannot assign seat0 (are you root?)")
	}
	return c, nil
}

// Stop makes Run return. It may be called from any goroutine.
func (c *Context) Stop() {
	c.stop.Store(true)
	var one [8]byte
	one[0] = 1
	_, _ = unix.Write(c.wake, one[:])
}

// Run dispatches events to handle until handle returns true or Stop is
// called. Only events from grabbed devices are passed on.
func (c *Context) Run(handle func(Event) bool) error {
	lifd := int32(liGetFD(c.li))
	pfds := []unix.PollFd{{Fd: lifd, Events: unix.POLLIN}, {Fd: int32(c.wake), Events: unix.POLLIN}}
	done := false
	for {
		// Dispatch before polling: libinput queues the initial
		// DEVICE_ADDED events without making its fd readable.
		if liDispatch(c.li) != 0 {
			return errors.New("libinput_dispatch failed")
		}
		for ev := liGetEvent(c.li); ev != 0; ev = liGetEvent(c.li) {
			if !done {
				if e, ok := c.convert(ev); ok && handle(e) {
					done = true
				}
			}
			liEventDestroy(ev)
		}
		if done || c.stop.Load() {
			return nil
		}
		c.grabPending()
		timeout := -1
		if c.anyPending() {
			timeout = 20
		}
		if _, err := unix.Poll(pfds, timeout); err != nil && !errors.Is(err, unix.EINTR) {
			return fmt.Errorf("poll: %w", err)
		}
		if c.stop.Load() {
			return nil
		}
	}
}

func (c *Context) anyPending() bool {
	for _, d := range c.devs {
		if d.wanted && !d.grabbed {
			return true
		}
	}
	return false
}

// grabPending grabs wanted devices once no key or button is held on them,
// so the local desktop never misses a release (e.g. of the Enter key that
// started ukvm).
func (c *Context) grabPending() {
	for _, d := range c.devs {
		if !d.wanted || d.grabbed {
			continue
		}
		if keysDown(d.fd) {
			if time.Since(d.pendingSince) < grabTimeout {
				if !d.waitLogged && time.Since(d.pendingSince) > 500*time.Millisecond {
					c.opts.Logf("waiting for keys/buttons to be released on %q", d.name)
					d.waitLogged = true
				}
				continue
			}
			c.opts.Logf("%q still reports held keys; grabbing anyway", d.name)
		}
		if err := grab(d.fd, true); err != nil {
			c.opts.Logf("cannot grab %s (%q): %v", d.path, d.name, err)
			d.wanted = false
			continue
		}
		d.grabbed = true
		c.opts.Logf("grabbed %s (%s)", d.path, d.name)
	}
}

func (c *Context) deviceAdded(dev uintptr) {
	path := "/dev/input/" + liDeviceGetSysname(dev)
	d := &device{path: path, name: liDeviceGetName(dev), fd: -1, pendingSince: time.Now()}
	if fd, ok := c.fds[path]; ok {
		d.fd = fd
	}
	var keyboard, pointer bool
	if ud := liDeviceGetUdevDevice(dev); ud != 0 {
		prop := func(k string) bool { return udevDeviceGetPropertyValue(ud, k) == "1" }
		keyboard = prop("ID_INPUT_KEYBOARD")
		d.touchpad = prop("ID_INPUT_TOUCHPAD")
		pointer = prop("ID_INPUT_MOUSE") || d.touchpad || prop("ID_INPUT_POINTINGSTICK") || prop("ID_INPUT_TRACKBALL")
		udevDeviceUnref(ud)
	}
	d.keyboard = keyboard
	// Never grab ukvm's own gadget devices (e.g. imported locally over
	// USB/IP), which would feed our output back as input.
	own := strings.HasPrefix(d.name, "ukvm ")
	d.wanted = !own && (keyboard || pointer) && d.fd >= 0 &&
		(len(c.opts.Only) == 0 || slices.Contains(c.opts.Only, path))
	c.devs[dev] = d
	if c.opts.Debugf != nil {
		c.opts.Debugf("device added: %s %q keyboard=%v pointer=%v grab=%v", path, d.name, keyboard, pointer, d.wanted)
	}
	if !d.wanted {
		// Not forwarded: let libinput close it, so ukvm neither processes
		// its events nor runs timers (tapping, typing detection) for it.
		liDeviceSetSendEvents(dev, sendEventsDisabled)
	}
}

func (c *Context) deviceRemoved(dev uintptr) {
	if d := c.devs[dev]; d != nil {
		if d.grabbed {
			c.opts.Logf("device removed: %s (%s)", d.path, d.name)
		}
		delete(c.devs, dev)
	}
}

// convert turns a libinput event into an Event. ok is false for events
// that are handled internally or ignored.
func (c *Context) convert(ev uintptr) (e Event, ok bool) {
	typ := liEventGetType(ev)
	dev := liEventGetDevice(ev)
	switch typ {
	case evDeviceAdded:
		c.deviceAdded(dev)
		return e, false
	case evDeviceRemoved:
		c.deviceRemoved(dev)
		return e, false
	}
	d := c.devs[dev]
	if d == nil || !d.grabbed {
		return e, false
	}
	switch typ {
	case evKeyboardKey:
		k := liEventGetKeyboardEvent(ev)
		code := liKeyboardGetKey(k)
		if code > 0xffff {
			return e, false
		}
		return Event{Kind: KindKey, Code: uint16(code), Pressed: liKeyboardGetKeyState(k) == 1}, true
	case evPointerMotion:
		p := liEventGetPointerEvent(ev)
		return Event{
			Kind: KindMotion,
			DX:   liPointerGetDX(p), DY: liPointerGetDY(p),
			UDX: liPointerGetDXUnaccel(p), UDY: liPointerGetDYUnaccel(p),
			Touchpad: d.touchpad,
		}, true
	case evPointerMotionAbsolute:
		p := liEventGetPointerEvent(ev)
		const scale = 1 << 20
		return Event{
			Kind: KindMotionAbs,
			AbsX: liPointerGetAbsXTransf(p, scale) / scale,
			AbsY: liPointerGetAbsYTransf(p, scale) / scale,
		}, true
	case evPointerButton:
		p := liEventGetPointerEvent(ev)
		code := liPointerGetButton(p)
		if code > 0xffff {
			return e, false
		}
		return Event{Kind: KindButton, Code: uint16(code), Pressed: liPointerGetButtonState(p) == 1}, true
	case evPointerScrollWheel, evPointerScrollFinger, evPointerScrollContinuous:
		p := liEventGetPointerEvent(ev)
		e = Event{Kind: KindScroll}
		get := liPointerGetScrollValue
		switch typ {
		case evPointerScrollWheel:
			e.Source = ScrollWheel
			get = liPointerGetScrollV120
		case evPointerScrollFinger:
			e.Source = ScrollFinger
		default:
			e.Source = ScrollContinuous
		}
		if liPointerHasAxis(p, axisScrollVertical) != 0 {
			e.V = get(p, axisScrollVertical)
		}
		if liPointerHasAxis(p, axisScrollHorizontal) != 0 {
			e.H = get(p, axisScrollHorizontal)
		}
		return e, true
	}
	// evPointerAxis duplicates the scroll events; gestures, touch, tablet
	// and switch events are not forwarded.
	return e, false
}

// Grabbed returns the number of grabbed devices.
func (c *Context) Grabbed() int {
	n := 0
	for _, d := range c.devs {
		if d.grabbed {
			n++
		}
	}
	return n
}

// Close waits (up to wait) until no key or button is held on any grabbed
// device, so the local desktop does not receive stray releases, then
// releases all grabs and destroys the context.
func (c *Context) Close(wait time.Duration) {
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		held := false
		for _, d := range c.devs {
			if d.grabbed && keysDown(d.fd) {
				held = true
				break
			}
		}
		if !held {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, d := range c.devs {
		if d.grabbed {
			_ = grab(d.fd, false)
			d.grabbed = false
		}
	}
	c.cleanup()
}

func (c *Context) cleanup() {
	if c.li != 0 {
		liUnref(c.li) // closes the devices through close_restricted
		c.li = 0
	}
	if c.udev != 0 {
		udevUnref(c.udev)
		c.udev = 0
	}
	if c.wake >= 0 {
		_ = unix.Close(c.wake)
		c.wake = -1
	}
	current = nil
}
