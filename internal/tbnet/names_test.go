package tbnet

import (
	"encoding/binary"
	"net"
	"testing"
)

func query(id uint16, name string, qtype, class uint16) []byte {
	b := make([]byte, 12)
	binary.BigEndian.PutUint16(b[0:], id)
	binary.BigEndian.PutUint16(b[4:], 1)
	for _, l := range splitLabels(name) {
		b = append(b, byte(len(l)))
		b = append(b, l...)
	}
	b = append(b, 0)
	b = binary.BigEndian.AppendUint16(b, qtype)
	return binary.BigEndian.AppendUint16(b, class)
}

func splitLabels(s string) []string {
	var out []string
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == '.' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return out
}

func TestLLMNRAnswer(t *testing.T) {
	q, err := parseQuery(query(0x1234, "UKVM", dnsTypeA, dnsClassIN))
	if err != nil || q.name != "UKVM" || q.qtype != dnsTypeA {
		t.Fatalf("%+v %v", q, err)
	}
	ip := net.IPv4(169, 254, 199, 172)
	a := answer(q, ip, false, true)
	if id, fl := binary.BigEndian.Uint16(a), binary.BigEndian.Uint16(a[2:]); id != 0x1234 || fl != 0x8000 {
		t.Fatalf("id %04x flags %04x", id, fl)
	}
	if qd, an := binary.BigEndian.Uint16(a[4:]), binary.BigEndian.Uint16(a[6:]); qd != 1 || an != 1 {
		t.Fatalf("qd %d an %d", qd, an)
	}
	if got := net.IP(a[len(a)-4:]); !got.Equal(ip) {
		t.Fatalf("address %v", got)
	}
}

func TestMDNSMulticastAnswer(t *testing.T) {
	q, err := parseQuery(query(7, "ukvm.local", dnsTypeA, dnsClassIN))
	if err != nil || q.name != "ukvm.local" || q.unicastResponse {
		t.Fatalf("%+v %v", q, err)
	}
	a := answer(q, net.IPv4(169, 254, 1, 2), true, false)
	if id, fl, qd := binary.BigEndian.Uint16(a), binary.BigEndian.Uint16(a[2:]), binary.BigEndian.Uint16(a[4:]); id != 0 || fl != 0x8400 || qd != 0 {
		t.Fatalf("id %d flags %04x qd %d", id, fl, qd)
	}
	// name "ukvm.local" + type, class (with cache flush), ttl, rdlength, ip
	if len(a) != 12+12+2+2+4+2+4 {
		t.Fatalf("length %d", len(a))
	}
}

func TestParseQueryRejects(t *testing.T) {
	resp := query(1, "ukvm", dnsTypeA, dnsClassIN)
	resp[2] = 0x80 // QR set
	if _, err := parseQuery(resp); err == nil {
		t.Fatal("response accepted as query")
	}
	if _, err := parseQuery([]byte{1, 2, 3}); err == nil {
		t.Fatal("short message accepted")
	}
}
