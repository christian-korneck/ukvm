package usbip

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"golang.org/x/sys/unix"
)

// USB/IP protocol constants (tools/usb/usbip/src/usbip_network.h).
const (
	Port = 3240

	protoVersion = 0x0111

	opReqDevlist = 0x8005
	opRepDevlist = 0x0005
	opReqImport  = 0x8003
	opRepImport  = 0x0003

	stOK      = 0
	stNA      = 1
	stDevBusy = 2
	stNoDev   = 4

	pathSize  = 256
	busIDSize = 32
	// DeviceRecordLen is the size of struct usbip_usb_device on the wire.
	DeviceRecordLen = pathSize + busIDSize + 3*4 + 3*2 + 6
)

// opCommon encodes the 8-byte header of every request and reply.
func opCommon(code uint16, status uint32) []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint16(b[0:], protoVersion)
	binary.BigEndian.PutUint16(b[2:], code)
	binary.BigEndian.PutUint32(b[4:], status)
	return b
}

// deviceRecord encodes struct usbip_usb_device like usbipd does for a
// usbip-vudc device (usbip_device_driver.c): identity from the device
// descriptor, no interface list.
func deviceRecord(path, busid string, speed uint32, desc []byte) []byte {
	b := make([]byte, DeviceRecordLen)
	copy(b[0:pathSize-1], path)
	copy(b[pathSize:pathSize+busIDSize-1], busid)
	o := pathSize + busIDSize
	binary.BigEndian.PutUint32(b[o:], 0)   // busnum
	binary.BigEndian.PutUint32(b[o+4:], 0) // devnum
	binary.BigEndian.PutUint32(b[o+8:], speed)
	o += 12
	binary.BigEndian.PutUint16(b[o:], binary.LittleEndian.Uint16(desc[8:]))    // idVendor
	binary.BigEndian.PutUint16(b[o+2:], binary.LittleEndian.Uint16(desc[10:])) // idProduct
	binary.BigEndian.PutUint16(b[o+4:], binary.LittleEndian.Uint16(desc[12:])) // bcdDevice
	o += 6
	b[o] = desc[4]    // bDeviceClass
	b[o+1] = desc[5]  // bDeviceSubClass
	b[o+2] = desc[6]  // bDeviceProtocol
	b[o+3] = 0        // bConfigurationValue
	b[o+4] = desc[17] // bNumConfigurations
	b[o+5] = 0        // bNumInterfaces
	return b
}

// Server answers USB/IP clients and hands imported connections to the
// kernel (usbip-vudc), like `usbipd --device`.
type Server struct {
	V    *VUDC
	Logf func(format string, args ...any)
}

func (s *Server) logf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
	}
}

// Serve accepts clients until ctx is cancelled. Clients are handled one at
// a time.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	go func() {
		<-ctx.Done()
		ln.Close()
	}()
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return err
		}
		tc, ok := c.(*net.TCPConn)
		if !ok {
			c.Close()
			continue
		}
		if err := s.handle(tc); err != nil {
			s.logf("USB/IP client %s: %v", c.RemoteAddr(), err)
		}
	}
}

func (s *Server) record() ([]byte, error) {
	desc, err := s.V.DeviceDescriptor()
	if err != nil {
		return nil, err
	}
	return deviceRecord(s.V.PlatformDir(), s.V.Name, s.V.Speed(), desc), nil
}

// handle processes one request. After a successful import the socket
// belongs to the kernel; our descriptors are closed either way.
func (s *Server) handle(c *net.TCPConn) error {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	hdr := make([]byte, 8)
	if _, err := io.ReadFull(c, hdr); err != nil {
		return fmt.Errorf("reading request: %w", err)
	}
	if v := binary.BigEndian.Uint16(hdr[0:]); v != protoVersion {
		return fmt.Errorf("unsupported protocol version %#04x", v)
	}
	switch code := binary.BigEndian.Uint16(hdr[2:]); code {
	case opReqDevlist:
		return s.devlist(c)
	case opReqImport:
		return s.importDevice(c)
	default:
		return fmt.Errorf("unsupported request %#04x", code)
	}
}

func (s *Server) devlist(c *net.TCPConn) error {
	var devs [][]byte
	if st, err := s.V.Status(); err == nil && st == StatusAvailable {
		if rec, err := s.record(); err == nil {
			devs = append(devs, rec)
		}
	}
	reply := opCommon(opRepDevlist, stOK)
	reply = binary.BigEndian.AppendUint32(reply, uint32(len(devs)))
	for _, d := range devs {
		reply = append(reply, d...)
	}
	_, err := c.Write(reply)
	return err
}

func (s *Server) importDevice(c *net.TCPConn) error {
	req := make([]byte, busIDSize)
	if _, err := io.ReadFull(c, req); err != nil {
		return fmt.Errorf("reading import request: %w", err)
	}
	busid := string(req)
	if i := indexNUL(req); i >= 0 {
		busid = string(req[:i])
	}
	if busid != s.V.Name {
		_, _ = c.Write(opCommon(opRepImport, stNoDev))
		return fmt.Errorf("unknown bus id %q (export is %s)", busid, s.V.Name)
	}
	if st, err := s.V.Status(); err != nil || st != StatusAvailable {
		_, _ = c.Write(opCommon(opRepImport, stDevBusy))
		return errors.New("device busy (already attached)")
	}
	rec, err := s.record()
	if err != nil {
		_, _ = c.Write(opCommon(opRepImport, stNA))
		return err
	}

	// Hand the socket to the kernel the way usbipd does: set TCP_NODELAY,
	// write the descriptor number to usbip_sockfd, then send the reply.
	// File() returns a blocking duplicate sharing the socket.
	f, err := c.File()
	if err != nil {
		_, _ = c.Write(opCommon(opRepImport, stNA))
		return err
	}
	defer f.Close()
	fd := f.Fd()
	_ = unix.SetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_NODELAY, 1)
	if err := s.V.Export(fd); err != nil {
		writeAll(int(fd), opCommon(opRepImport, stNA))
		return fmt.Errorf("handing connection to %s: %w", s.V.Name, err)
	}
	if err := writeAll(int(fd), append(opCommon(opRepImport, stOK), rec...)); err != nil {
		return fmt.Errorf("sending import reply: %w", err)
	}
	s.logf("USB/IP client %s attached", c.RemoteAddr())
	return nil
}

func indexNUL(b []byte) int {
	for i, x := range b {
		if x == 0 {
			return i
		}
	}
	return -1
}

func writeAll(fd int, b []byte) error {
	for len(b) > 0 {
		n, err := unix.Write(fd, b)
		if err != nil {
			if errors.Is(err, unix.EINTR) {
				continue
			}
			return err
		}
		b = b[n:]
	}
	return nil
}
