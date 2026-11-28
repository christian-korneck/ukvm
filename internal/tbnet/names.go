package tbnet

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"strings"
)

// Name resolution on the Thunderbolt link, so the other computer can reach
// ukvm by name instead of by its (link-local) address: a minimal responder
// for LLMNR (RFC 4795, single-label names such as "ukvm") and mDNS
// (RFC 6762, "ukvm.local"), answering A queries with the link's address.

var (
	llmnrGroup = &net.UDPAddr{IP: net.IPv4(224, 0, 0, 252), Port: 5355}
	mdnsGroup  = &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}
)

const (
	dnsTypeA   = 1
	dnsTypeANY = 255
	dnsClassIN = 1
)

// ServeNames answers LLMNR queries for name and mDNS queries for
// name+".local" on the link until ctx is cancelled.
func (l *Link) ServeNames(ctx context.Context, name string, logf func(string, ...any)) error {
	ifi, err := net.InterfaceByIndex(l.Index)
	if err != nil {
		return err
	}
	llmnr, err := net.ListenMulticastUDP("udp4", ifi, llmnrGroup)
	if err != nil {
		return err
	}
	mdns, err := net.ListenMulticastUDP("udp4", ifi, mdnsGroup)
	if err != nil {
		llmnr.Close()
		return err
	}
	go func() {
		<-ctx.Done()
		llmnr.Close()
		mdns.Close()
	}()
	done := make(chan struct{}, 2)
	go func() { l.respond(llmnr, name, false); done <- struct{}{} }()
	go func() { l.respond(mdns, name+".local", true); done <- struct{}{} }()
	<-done
	<-done
	return nil
}

func (l *Link) respond(c *net.UDPConn, name string, mdns bool) {
	buf := make([]byte, 1500)
	for {
		n, src, err := c.ReadFromUDP(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		q, err := parseQuery(buf[:n])
		if err != nil || !strings.EqualFold(q.name, name) ||
			(q.qtype != dnsTypeA && q.qtype != dnsTypeANY) {
			continue
		}
		to := src
		unicast := !mdns || src.Port != mdnsGroup.Port || q.unicastResponse
		if !unicast {
			to = mdnsGroup
		}
		_, _ = c.WriteToUDP(answer(q, l.IP, mdns, unicast), to)
	}
}

type dnsQuery struct {
	id              uint16
	question        []byte // the raw question section (name, type, class)
	name            string
	qtype           uint16
	unicastResponse bool // mDNS "QU" bit
}

// parseQuery parses a standard query with exactly one question and no
// name compression in the question.
func parseQuery(b []byte) (*dnsQuery, error) {
	if len(b) < 12 {
		return nil, errors.New("short message")
	}
	flags := binary.BigEndian.Uint16(b[2:])
	if flags&0x8000 != 0 || flags&0x7800 != 0 { // response, or not a standard query
		return nil, errors.New("not a query")
	}
	if binary.BigEndian.Uint16(b[4:]) != 1 {
		return nil, errors.New("need exactly one question")
	}
	var labels []string
	i := 12
	for {
		if i >= len(b) {
			return nil, errors.New("truncated name")
		}
		l := int(b[i])
		if l == 0 {
			i++
			break
		}
		if l&0xc0 != 0 || i+1+l > len(b) {
			return nil, errors.New("unsupported name")
		}
		labels = append(labels, string(b[i+1:i+1+l]))
		i += 1 + l
	}
	if i+4 > len(b) {
		return nil, errors.New("truncated question")
	}
	class := binary.BigEndian.Uint16(b[i+2:])
	return &dnsQuery{
		id:              binary.BigEndian.Uint16(b[0:]),
		question:        append([]byte(nil), b[12:i+4]...),
		name:            strings.Join(labels, "."),
		qtype:           binary.BigEndian.Uint16(b[i:]),
		unicastResponse: class&0x8000 != 0,
	}, nil
}

// answer builds the response with one A record pointing to ip.
func answer(q *dnsQuery, ip net.IP, mdns, unicast bool) []byte {
	b := make([]byte, 12)
	flags := uint16(0x8000) // QR
	class := uint16(dnsClassIN)
	ttl := uint32(30)
	id := q.id
	includeQuestion := true
	if mdns {
		flags |= 0x0400 // AA
		class |= 0x8000 // cache flush
		ttl = 120
		if !unicast {
			id = 0
			includeQuestion = false
		}
	}
	binary.BigEndian.PutUint16(b[0:], id)
	binary.BigEndian.PutUint16(b[2:], flags)
	binary.BigEndian.PutUint16(b[6:], 1) // ANCOUNT
	var name []byte
	if includeQuestion {
		binary.BigEndian.PutUint16(b[4:], 1) // QDCOUNT
		b = append(b, q.question...)
		name = []byte{0xc0, 12} // pointer to the question's name
	} else {
		name = q.question[:len(q.question)-4]
	}
	b = append(b, name...)
	b = binary.BigEndian.AppendUint16(b, dnsTypeA)
	b = binary.BigEndian.AppendUint16(b, class)
	b = binary.BigEndian.AppendUint32(b, ttl)
	b = binary.BigEndian.AppendUint16(b, 4)
	return append(b, ip.To4()...)
}
