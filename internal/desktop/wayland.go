package desktop

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
)

// A minimal Wayland client: it asks the compositor for the logical layout
// of all outputs (wl_output + zxdg_output_manager_v1) and returns the
// bounding box. Only the handful of messages needed are implemented.

type wlConn struct {
	c      net.Conn
	r      *bufio.Reader
	nextID uint32
}

func (w *wlConn) newID() uint32 {
	w.nextID++
	return w.nextID
}

// send writes a request. Arguments may be uint32, int32 or string.
func (w *wlConn) send(obj uint32, opcode uint16, args ...any) error {
	var p []byte
	for _, a := range args {
		switch v := a.(type) {
		case uint32:
			p = binary.NativeEndian.AppendUint32(p, v)
		case int32:
			p = binary.NativeEndian.AppendUint32(p, uint32(v))
		case string:
			p = binary.NativeEndian.AppendUint32(p, uint32(len(v)+1))
			p = append(p, v...)
			p = append(p, 0)
			for len(p)%4 != 0 {
				p = append(p, 0)
			}
		default:
			return fmt.Errorf("wayland: unsupported argument %T", a)
		}
	}
	msg := binary.NativeEndian.AppendUint32(nil, obj)
	msg = binary.NativeEndian.AppendUint32(msg, uint32(8+len(p))<<16|uint32(opcode))
	_, err := w.c.Write(append(msg, p...))
	return err
}

func (w *wlConn) read() (obj uint32, opcode uint16, payload wlArgs, err error) {
	var hdr [8]byte
	if _, err = io.ReadFull(w.r, hdr[:]); err != nil {
		return
	}
	obj = binary.NativeEndian.Uint32(hdr[0:])
	so := binary.NativeEndian.Uint32(hdr[4:])
	size := int(so >> 16)
	opcode = uint16(so & 0xffff)
	if size < 8 {
		err = errors.New("wayland: bad message size")
		return
	}
	buf := make([]byte, size-8)
	if _, err = io.ReadFull(w.r, buf); err != nil {
		return
	}
	return obj, opcode, wlArgs{b: buf}, nil
}

type wlArgs struct {
	b   []byte
	err bool
}

func (a *wlArgs) u32() uint32 {
	if len(a.b) < 4 {
		a.err = true
		return 0
	}
	v := binary.NativeEndian.Uint32(a.b)
	a.b = a.b[4:]
	return v
}

func (a *wlArgs) i32() int32 { return int32(a.u32()) }

func (a *wlArgs) str() string {
	n := int(a.u32())
	if n == 0 {
		return ""
	}
	padded := (n + 3) &^ 3
	if len(a.b) < padded {
		a.err = true
		return ""
	}
	s := string(a.b[:n-1])
	a.b = a.b[padded:]
	return s
}

type wlOutput struct {
	id, xdgID      uint32
	x, y           int32
	modeW, modeH   int32
	scale          int32
	transform      int32
	lx, ly, lw, lh int32
	hasLogical     bool
	hasMode        bool
}

const displayID = 1

func waylandDesktop(sock string) (Rect, error) {
	c, err := net.DialTimeout("unix", sock, time.Second)
	if err != nil {
		return Rect{}, err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	w := &wlConn{c: c, r: bufio.NewReader(c), nextID: displayID}

	registry := w.newID()
	if err := w.send(displayID, 1, registry); err != nil { // wl_display.get_registry
		return Rect{}, err
	}
	type global struct {
		name    uint32
		version uint32
	}
	var outputGlobals []global
	var xdgMgr *global
	err = w.roundtrip(func(obj uint32, op uint16, a wlArgs) {
		if obj == registry && op == 0 { // wl_registry.global
			name, iface, version := a.u32(), a.str(), a.u32()
			switch iface {
			case "wl_output":
				outputGlobals = append(outputGlobals, global{name, version})
			case "zxdg_output_manager_v1":
				xdgMgr = &global{name, version}
			}
		}
	})
	if err != nil {
		return Rect{}, err
	}
	if len(outputGlobals) == 0 {
		return Rect{}, errors.New("wayland: no outputs")
	}

	outputs := make([]*wlOutput, len(outputGlobals))
	byID := map[uint32]*wlOutput{}
	for i, g := range outputGlobals {
		o := &wlOutput{id: w.newID(), scale: 1}
		outputs[i] = o
		byID[o.id] = o
		// wl_registry.bind(name, interface, version, new_id)
		if err := w.send(registry, 0, g.name, "wl_output", min(g.version, 3), o.id); err != nil {
			return Rect{}, err
		}
	}
	byXdgID := map[uint32]*wlOutput{}
	if xdgMgr != nil {
		mgr := w.newID()
		if err := w.send(registry, 0, xdgMgr.name, "zxdg_output_manager_v1", min(xdgMgr.version, 3), mgr); err != nil {
			return Rect{}, err
		}
		for _, o := range outputs {
			o.xdgID = w.newID()
			byXdgID[o.xdgID] = o
			if err := w.send(mgr, 1, o.xdgID, o.id); err != nil { // get_xdg_output
				return Rect{}, err
			}
		}
	}
	err = w.roundtrip(func(obj uint32, op uint16, a wlArgs) {
		if o := byID[obj]; o != nil {
			switch op {
			case 0: // geometry
				o.x, o.y = a.i32(), a.i32()
				_, _, _ = a.i32(), a.i32(), a.i32() // physical size, subpixel
				_, _ = a.str(), a.str()             // make, model
				o.transform = a.i32()
			case 1: // mode
				flags, mw, mh := a.u32(), a.i32(), a.i32()
				if flags&1 != 0 { // current
					o.modeW, o.modeH, o.hasMode = mw, mh, true
				}
			case 3: // scale
				if s := a.i32(); s > 0 {
					o.scale = s
				}
			}
		}
		if o := byXdgID[obj]; o != nil {
			switch op {
			case 0: // logical_position
				o.lx, o.ly = a.i32(), a.i32()
			case 1: // logical_size
				o.lw, o.lh = a.i32(), a.i32()
				o.hasLogical = true
			}
		}
	})
	if err != nil {
		return Rect{}, err
	}
	var rs []Rect
	for _, o := range outputs {
		switch {
		case o.hasLogical && o.lw > 0 && o.lh > 0:
			rs = append(rs, Rect{int(o.lx), int(o.ly), int(o.lw), int(o.lh)})
		case o.hasMode:
			mw, mh := o.modeW/o.scale, o.modeH/o.scale
			if o.transform%2 == 1 { // 90 or 270 degrees
				mw, mh = mh, mw
			}
			rs = append(rs, Rect{int(o.x), int(o.y), int(mw), int(mh)})
		}
	}
	if len(rs) == 0 {
		return Rect{}, errors.New("wayland: no output geometry")
	}
	return Union(rs), nil
}

// roundtrip sends wl_display.sync and dispatches events to fn until the
// compositor answers it.
func (w *wlConn) roundtrip(fn func(obj uint32, op uint16, a wlArgs)) error {
	cb := w.newID()
	if err := w.send(displayID, 0, cb); err != nil { // wl_display.sync
		return err
	}
	for {
		obj, op, a, err := w.read()
		if err != nil {
			return err
		}
		switch {
		case obj == cb && op == 0: // wl_callback.done
			return nil
		case obj == displayID && op == 0: // wl_display.error
			_, code, msg := a.u32(), a.u32(), a.str()
			return fmt.Errorf("wayland error %d: %s", code, msg)
		case obj == displayID:
			// delete_id: ignore
		default:
			fn(obj, op, a)
		}
	}
}
