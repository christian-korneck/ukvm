package input

import (
	"fmt"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

// Bindings to libinput and libudev, loaded at runtime with purego (no cgo).

// libinput event types (libinput.h).
const (
	evDeviceAdded             = 1
	evDeviceRemoved           = 2
	evKeyboardKey             = 300
	evPointerMotion           = 400
	evPointerMotionAbsolute   = 401
	evPointerButton           = 402
	evPointerAxis             = 403 // deprecated duplicate of the scroll events below
	evPointerScrollWheel      = 404
	evPointerScrollFinger     = 405
	evPointerScrollContinuous = 406
)

const (
	axisScrollVertical   = 0
	axisScrollHorizontal = 1

	logPriorityDebug = 10
	logPriorityInfo  = 20
	logPriorityError = 30

	sendEventsDisabled = 1 << 0 // LIBINPUT_CONFIG_SEND_EVENTS_DISABLED
)

var (
	loadOnce sync.Once
	loadErr  error

	udevNew                    func() uintptr
	udevUnref                  func(u uintptr) uintptr
	udevDeviceUnref            func(d uintptr) uintptr
	udevDeviceGetPropertyValue func(d uintptr, key string) string

	liUdevCreateContext func(iface *liInterface, userData uintptr, udev uintptr) uintptr
	liUdevAssignSeat    func(li uintptr, seat string) int32
	liUnref             func(li uintptr) uintptr
	liGetFD             func(li uintptr) int32
	liDispatch          func(li uintptr) int32
	liGetEvent          func(li uintptr) uintptr
	liLogSetPriority    func(li uintptr, prio int32)
	liLogSetHandler     func(li uintptr, handler uintptr)

	liEventGetType          func(ev uintptr) int32
	liEventDestroy          func(ev uintptr)
	liEventGetDevice        func(ev uintptr) uintptr
	liEventGetKeyboardEvent func(ev uintptr) uintptr
	liEventGetPointerEvent  func(ev uintptr) uintptr
	liKeyboardGetKey        func(kev uintptr) uint32
	liKeyboardGetKeyState   func(kev uintptr) int32
	liPointerGetDX          func(p uintptr) float64
	liPointerGetDY          func(p uintptr) float64
	liPointerGetDXUnaccel   func(p uintptr) float64
	liPointerGetDYUnaccel   func(p uintptr) float64
	liPointerGetAbsXTransf  func(p uintptr, width uint32) float64
	liPointerGetAbsYTransf  func(p uintptr, height uint32) float64
	liPointerGetButton      func(p uintptr) uint32
	liPointerGetButtonState func(p uintptr) int32
	liPointerHasAxis        func(p uintptr, axis int32) int32
	liPointerGetScrollValue func(p uintptr, axis int32) float64
	liPointerGetScrollV120  func(p uintptr, axis int32) float64
	liDeviceGetSysname      func(d uintptr) string
	liDeviceGetName         func(d uintptr) string
	liDeviceGetUdevDevice   func(d uintptr) uintptr
	liDeviceSetSendEvents   func(d uintptr, mode uint32) int32

	vsnprintf func(buf *byte, size uintptr, format *byte, ap uintptr) int32

	cbOpen, cbClose, cbLog uintptr
)

// liInterface mirrors struct libinput_interface. libinput keeps the
// pointer, so it must stay alive (it is stored in a package variable).
type liInterface struct {
	openRestricted  uintptr
	closeRestricted uintptr
}

// Load loads libinput and libudev. It is safe to call more than once.
func Load() error {
	loadOnce.Do(func() { loadErr = load() })
	return loadErr
}

func dlopenAny(names ...string) (uintptr, error) {
	var err error
	for _, n := range names {
		var h uintptr
		if h, err = purego.Dlopen(n, purego.RTLD_NOW|purego.RTLD_GLOBAL); err == nil {
			return h, nil
		}
	}
	return 0, err
}

func load() (err error) {
	udev, err := dlopenAny("libudev.so.1", "libudev.so")
	if err != nil {
		return fmt.Errorf("cannot load libudev: %w", err)
	}
	li, err := dlopenAny("libinput.so.10", "libinput.so")
	if err != nil {
		return fmt.Errorf("cannot load libinput (install the libinput package): %w", err)
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("libinput: %v", r)
		}
	}()
	reg := purego.RegisterLibFunc
	reg(&udevNew, udev, "udev_new")
	reg(&udevUnref, udev, "udev_unref")
	reg(&udevDeviceUnref, udev, "udev_device_unref")
	reg(&udevDeviceGetPropertyValue, udev, "udev_device_get_property_value")

	reg(&liUdevCreateContext, li, "libinput_udev_create_context")
	reg(&liUdevAssignSeat, li, "libinput_udev_assign_seat")
	reg(&liUnref, li, "libinput_unref")
	reg(&liGetFD, li, "libinput_get_fd")
	reg(&liDispatch, li, "libinput_dispatch")
	reg(&liGetEvent, li, "libinput_get_event")
	reg(&liLogSetPriority, li, "libinput_log_set_priority")
	reg(&liLogSetHandler, li, "libinput_log_set_handler")
	reg(&liEventGetType, li, "libinput_event_get_type")
	reg(&liEventDestroy, li, "libinput_event_destroy")
	reg(&liEventGetDevice, li, "libinput_event_get_device")
	reg(&liEventGetKeyboardEvent, li, "libinput_event_get_keyboard_event")
	reg(&liEventGetPointerEvent, li, "libinput_event_get_pointer_event")
	reg(&liKeyboardGetKey, li, "libinput_event_keyboard_get_key")
	reg(&liKeyboardGetKeyState, li, "libinput_event_keyboard_get_key_state")
	reg(&liPointerGetDX, li, "libinput_event_pointer_get_dx")
	reg(&liPointerGetDY, li, "libinput_event_pointer_get_dy")
	reg(&liPointerGetDXUnaccel, li, "libinput_event_pointer_get_dx_unaccelerated")
	reg(&liPointerGetDYUnaccel, li, "libinput_event_pointer_get_dy_unaccelerated")
	reg(&liPointerGetAbsXTransf, li, "libinput_event_pointer_get_absolute_x_transformed")
	reg(&liPointerGetAbsYTransf, li, "libinput_event_pointer_get_absolute_y_transformed")
	reg(&liPointerGetButton, li, "libinput_event_pointer_get_button")
	reg(&liPointerGetButtonState, li, "libinput_event_pointer_get_button_state")
	reg(&liPointerHasAxis, li, "libinput_event_pointer_has_axis")
	reg(&liPointerGetScrollValue, li, "libinput_event_pointer_get_scroll_value")
	reg(&liPointerGetScrollV120, li, "libinput_event_pointer_get_scroll_value_v120")
	reg(&liDeviceGetSysname, li, "libinput_device_get_sysname")
	reg(&liDeviceGetName, li, "libinput_device_get_name")
	reg(&liDeviceGetUdevDevice, li, "libinput_device_get_udev_device")
	reg(&liDeviceSetSendEvents, li, "libinput_device_config_send_events_set_mode")

	// Optional: format libinput's printf-style log messages.
	if libc, err := dlopenAny("libc.so.6", "libc.so"); err == nil {
		if sym, err := purego.Dlsym(libc, "vsnprintf"); err == nil {
			purego.RegisterFunc(&vsnprintf, sym)
		}
	}

	cbOpen = purego.NewCallback(openRestricted)
	cbClose = purego.NewCallback(closeRestricted)
	cbLog = purego.NewCallback(logHandler)
	return nil
}

// current is the context the callbacks belong to (one per process).
var current *Context

// openRestricted is libinput's open_restricted: it returns an fd or a
// negative errno.
func openRestricted(path *byte, flags uintptr, _ uintptr) uintptr {
	p := unix.BytePtrToString(path)
	fd, err := unix.Open(p, int(int32(flags))|unix.O_CLOEXEC, 0)
	if err != nil {
		errno, ok := err.(unix.Errno)
		if !ok {
			errno = unix.EIO
		}
		return uintptr(-int64(errno))
	}
	if c := current; c != nil {
		c.fds[p] = fd
	}
	return uintptr(fd)
}

func closeRestricted(fd uintptr, _ uintptr) {
	f := int(int32(fd))
	if c := current; c != nil {
		for p, x := range c.fds {
			if x == f {
				delete(c.fds, p)
			}
		}
	}
	_ = unix.Close(f)
}

// logHandler receives libinput's log messages. ap is a va_list, which is
// pointer-sized when passed as an argument on amd64 and arm64.
func logHandler(_ uintptr, priority uintptr, format *byte, ap uintptr) {
	c := current
	if c == nil || c.opts.Debugf == nil {
		return
	}
	msg := unix.BytePtrToString(format)
	if vsnprintf != nil {
		buf := make([]byte, 1024)
		if n := vsnprintf(&buf[0], uintptr(len(buf)), format, ap); n > 0 {
			msg = unix.ByteSliceToString(buf)
		}
	}
	for len(msg) > 0 && (msg[len(msg)-1] == '\n') {
		msg = msg[:len(msg)-1]
	}
	c.opts.Debugf("libinput: %s", msg)
}

// ioctl helpers for evdev.
const (
	iocRead  = 2
	iocWrite = 1
	keyMax   = 0x2ff
)

func ioc(dir, typ, nr, size uintptr) uintptr { return dir<<30 | size<<16 | typ<<8 | nr }

var (
	eviocgrab = ioc(iocWrite, 'E', 0x90, 4)
	eviocgkey = ioc(iocRead, 'E', 0x18, (keyMax+8)/8)
)

func grab(fd int, on bool) error {
	v := uintptr(0)
	if on {
		v = 1
	}
	_, _, e := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), eviocgrab, v)
	if e != 0 {
		return e
	}
	return nil
}

// keysDown reports whether any key or button is currently held on the
// device.
func keysDown(fd int) bool {
	var bits [(keyMax + 8) / 8]byte
	_, _, e := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), eviocgkey, uintptr(unsafe.Pointer(&bits[0])))
	if e != 0 {
		return false
	}
	for _, b := range bits {
		if b != 0 {
			return true
		}
	}
	return false
}
