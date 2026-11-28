package usbip

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// desc is a USB device descriptor: VID 0x1d6b, PID 0x0104, bcdDevice 0x0100.
var desc = []byte{18, 1, 0x00, 0x02, 0, 0, 0, 64, 0x6b, 0x1d, 0x04, 0x01, 0x00, 0x01, 1, 2, 3, 1}

func fakeSysfs(t *testing.T, status string) *VUDC {
	t.Helper()
	root := t.TempDir()
	v := &VUDC{SysRoot: root, Name: Name}
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(v.PlatformDir(), 0o755))
	must(os.MkdirAll(v.udcDir(), 0o755))
	must(os.WriteFile(filepath.Join(v.PlatformDir(), "usbip_status"), []byte(status+"\n"), 0o644))
	must(os.WriteFile(filepath.Join(v.PlatformDir(), "dev_desc"), desc, 0o644))
	must(os.WriteFile(filepath.Join(v.PlatformDir(), "usbip_sockfd"), nil, 0o644))
	must(os.WriteFile(filepath.Join(v.udcDir(), "current_speed"), []byte("high-speed\n"), 0o644))
	return v
}

func startServer(t *testing.T, v *VUDC) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = (&Server{V: v}).Serve(ctx, ln)
	}()
	t.Cleanup(func() { cancel(); <-done })
	return ln.Addr().String()
}

func roundtrip(t *testing.T, addr string, req []byte, n int) []byte {
	t.Helper()
	c, err := net.Dial("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Write(req); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(c, buf); err != nil {
		t.Fatalf("reading %d byte reply: %v", n, err)
	}
	return buf
}

func checkRecord(t *testing.T, r []byte) {
	t.Helper()
	if len(r) != DeviceRecordLen || DeviceRecordLen != 312 {
		t.Fatalf("record length %d", len(r))
	}
	if !strings.HasSuffix(strings.TrimRight(string(r[:256]), "\x00"), "/devices/platform/usbip-vudc.0") {
		t.Fatalf("path %q", strings.TrimRight(string(r[:256]), "\x00"))
	}
	if got := strings.TrimRight(string(r[256:288]), "\x00"); got != Name {
		t.Fatalf("busid %q", got)
	}
	o := 288
	if sp := binary.BigEndian.Uint32(r[o+8:]); sp != 3 {
		t.Fatalf("speed %d", sp)
	}
	o += 12
	if v, p, d := binary.BigEndian.Uint16(r[o:]), binary.BigEndian.Uint16(r[o+2:]), binary.BigEndian.Uint16(r[o+4:]); v != 0x1d6b || p != 0x0104 || d != 0x0100 {
		t.Fatalf("ids %04x:%04x %04x", v, p, d)
	}
	if r[o+6+4] != 1 || r[o+6+5] != 0 {
		t.Fatalf("bNumConfigurations=%d bNumInterfaces=%d", r[o+6+4], r[o+6+5])
	}
}

func TestDevlist(t *testing.T) {
	addr := startServer(t, fakeSysfs(t, "1"))
	r := roundtrip(t, addr, opCommon(opReqDevlist, 0), 8+4+DeviceRecordLen)
	if v, code, st := binary.BigEndian.Uint16(r), binary.BigEndian.Uint16(r[2:]), binary.BigEndian.Uint32(r[4:]); v != 0x0111 || code != opRepDevlist || st != 0 {
		t.Fatalf("header %04x %04x %d", v, code, st)
	}
	if n := binary.BigEndian.Uint32(r[8:]); n != 1 {
		t.Fatalf("ndev %d", n)
	}
	checkRecord(t, r[12:])
}

func TestDevlistBusyIsEmpty(t *testing.T) {
	addr := startServer(t, fakeSysfs(t, "2"))
	r := roundtrip(t, addr, opCommon(opReqDevlist, 0), 12)
	if n := binary.BigEndian.Uint32(r[8:]); n != 0 {
		t.Fatalf("ndev %d, want 0 while attached", n)
	}
}

func importReq(busid string) []byte {
	b := make([]byte, busIDSize)
	copy(b, busid)
	return append(opCommon(opReqImport, 0), b...)
}

func TestImport(t *testing.T) {
	v := fakeSysfs(t, "1")
	addr := startServer(t, v)
	r := roundtrip(t, addr, importReq(Name), 8+DeviceRecordLen)
	if code, st := binary.BigEndian.Uint16(r[2:]), binary.BigEndian.Uint32(r[4:]); code != opRepImport || st != 0 {
		t.Fatalf("reply %04x status %d", code, st)
	}
	checkRecord(t, r[8:])
	b, _ := os.ReadFile(filepath.Join(v.PlatformDir(), "usbip_sockfd"))
	if s := strings.TrimSpace(string(b)); s == "" || s == "-1" {
		t.Fatalf("socket fd not handed over: %q", s)
	}
}

func TestImportErrors(t *testing.T) {
	addr := startServer(t, fakeSysfs(t, "1"))
	if st := binary.BigEndian.Uint32(roundtrip(t, addr, importReq("1-1"), 8)[4:]); st != stNoDev {
		t.Fatalf("wrong busid: status %d", st)
	}
	addr = startServer(t, fakeSysfs(t, "2"))
	if st := binary.BigEndian.Uint32(roundtrip(t, addr, importReq(Name), 8)[4:]); st != stDevBusy {
		t.Fatalf("busy: status %d", st)
	}
}
