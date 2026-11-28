package tbnet

import (
	"net"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestFind(t *testing.T) {
	root := t.TempDir()
	old := SysRoot
	SysRoot = root
	t.Cleanup(func() { SysRoot = old })
	for _, d := range []string{"bus/thunderbolt", "bus/pci", "class/net/eth0/device", "class/net/tb1/device", "class/net/thunderbolt0", "class/net/lo"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(root, "bus/pci"), filepath.Join(root, "class/net/eth0/device/subsystem")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "bus/thunderbolt"), filepath.Join(root, "class/net/tb1/device/subsystem")); err != nil {
		t.Fatal(err)
	}
	if got, want := Find(), []string{"tb1", "thunderbolt0"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Find() = %v, want %v", got, want)
	}
}

func TestLinkLocalFor(t *testing.T) {
	ifi := &net.Interface{Name: "thunderbolt0", HardwareAddr: net.HardwareAddr{2, 0xc7, 0x5e, 0x67, 7, 10}}
	ip := linkLocalFor(ifi, nil)
	if ip[0] != 169 || ip[1] != 254 || ip[2] == 0 || ip[2] == 255 {
		t.Fatalf("not in 169.254.1.0-169.254.254.255: %v", ip)
	}
	if again := linkLocalFor(ifi, nil); !again.Equal(ip) {
		t.Fatalf("not stable: %v vs %v", ip, again)
	}
	if other := linkLocalFor(ifi, []net.IP{ip}); other.Equal(ip) {
		t.Fatalf("did not avoid the peer address %v", ip)
	}
}

func TestAddrPayload(t *testing.T) {
	p, err := addrPayload(7, net.IPv4(169, 254, 10, 20), 16)
	if err != nil {
		t.Fatal(err)
	}
	// ifaddrmsg (8) + 3 attributes of 4+4 bytes
	if len(p) != 8+3*8 || p[1] != 16 {
		t.Fatalf("payload %x", p)
	}
	if bcast := p[8+16+4 : 8+16+8]; !net.IP(bcast).Equal(net.IPv4(169, 254, 255, 255)) {
		t.Fatalf("broadcast %v", net.IP(bcast))
	}
	if _, err := addrPayload(1, net.ParseIP("fe80::1"), 64); err == nil {
		t.Fatal("expected error for IPv6")
	}
}
