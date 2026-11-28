package tbnet

import (
	"encoding/binary"
	"fmt"
	"net"

	"golang.org/x/sys/unix"
)

// Minimal rtnetlink client: bring a link up, add and remove an IPv4
// address (equivalent to `ip link set up` / `ip addr add|del`).

func nlRequest(msgType uint16, flags uint16, payload []byte) error {
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_CLOEXEC, unix.NETLINK_ROUTE)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if err := unix.Bind(fd, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return err
	}
	msg := make([]byte, unix.SizeofNlMsghdr, unix.SizeofNlMsghdr+len(payload))
	msg = append(msg, payload...)
	binary.NativeEndian.PutUint32(msg[0:], uint32(len(msg)))
	binary.NativeEndian.PutUint16(msg[4:], msgType)
	binary.NativeEndian.PutUint16(msg[6:], flags|unix.NLM_F_REQUEST|unix.NLM_F_ACK)
	binary.NativeEndian.PutUint32(msg[8:], 1) // seq
	if err := unix.Sendto(fd, msg, 0, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return err
	}
	buf := make([]byte, 4096)
	for {
		n, _, err := unix.Recvfrom(fd, buf, 0)
		if err != nil {
			return err
		}
		for b := buf[:n]; len(b) >= unix.SizeofNlMsghdr; {
			l := binary.NativeEndian.Uint32(b[0:])
			typ := binary.NativeEndian.Uint16(b[4:])
			if l < unix.SizeofNlMsghdr || int(l) > len(b) {
				return fmt.Errorf("netlink: bad message length %d", l)
			}
			if typ == unix.NLMSG_ERROR {
				if l < unix.SizeofNlMsghdr+4 {
					return fmt.Errorf("netlink: short error message")
				}
				if e := int32(binary.NativeEndian.Uint32(b[unix.SizeofNlMsghdr:])); e != 0 {
					return unix.Errno(-e)
				}
				return nil
			}
			b = b[(l+3)&^3:]
		}
	}
}

func rtattr(typ uint16, data []byte) []byte {
	b := make([]byte, 4, 4+len(data)+3)
	binary.NativeEndian.PutUint16(b[0:], uint16(4+len(data)))
	binary.NativeEndian.PutUint16(b[2:], typ)
	b = append(b, data...)
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

func addrPayload(index int, ip net.IP, prefLen int) ([]byte, error) {
	ip4 := ip.To4()
	if ip4 == nil {
		return nil, errNoIPv4
	}
	// struct ifaddrmsg
	p := []byte{unix.AF_INET, byte(prefLen), 0, unix.RT_SCOPE_LINK, 0, 0, 0, 0}
	binary.NativeEndian.PutUint32(p[4:], uint32(index))
	mask := net.CIDRMask(prefLen, 32)
	bcast := make(net.IP, 4)
	for i := range bcast {
		bcast[i] = ip4[i] | ^mask[i]
	}
	p = append(p, rtattr(unix.IFA_LOCAL, ip4)...)
	p = append(p, rtattr(unix.IFA_ADDRESS, ip4)...)
	p = append(p, rtattr(unix.IFA_BROADCAST, bcast)...)
	return p, nil
}

func addAddr(index int, ip net.IP, prefLen int) error {
	p, err := addrPayload(index, ip, prefLen)
	if err != nil {
		return err
	}
	return nlRequest(unix.RTM_NEWADDR, unix.NLM_F_CREATE|unix.NLM_F_EXCL, p)
}

func delAddr(index int, ip net.IP, prefLen int) error {
	p, err := addrPayload(index, ip, prefLen)
	if err != nil {
		return err
	}
	return nlRequest(unix.RTM_DELADDR, 0, p)
}

func linkUp(index int) error {
	// struct ifinfomsg: family, pad, type, index, flags, change
	p := make([]byte, unix.SizeofIfInfomsg)
	p[0] = unix.AF_UNSPEC
	binary.NativeEndian.PutUint32(p[4:], uint32(index))
	binary.NativeEndian.PutUint32(p[8:], unix.IFF_UP)
	binary.NativeEndian.PutUint32(p[12:], unix.IFF_UP)
	return nlRequest(unix.RTM_NEWLINK, 0, p)
}
