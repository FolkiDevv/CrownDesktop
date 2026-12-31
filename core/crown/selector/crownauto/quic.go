package crownauto

import (
	"bytes"
	"context"
	"crypto/rand"
	"net"
	"time"

	"github.com/sagernet/sing-box/adapter"
	E "github.com/sagernet/sing/common/exceptions"
	M "github.com/sagernet/sing/common/metadata"
)

// QUIC goes over UDP to port 443, and some servers that carry any other UDP drop just that: Xray refuses it with the
// flow xtls-rprx-vision, and does not say so. An application that tries QUIC there waits for nothing, and its silence
// looks like a server without UDP. So a server whose UDP works is also asked whether QUIC passes; where it does not,
// the flows to that port are refused at once and the application takes TCP (Outbound.refusesQUIC).

// quicLasts is how long a check that found no QUIC counts: the servers UDP goes through are checked every minute, one the
// user pinned may be not.
const (
	quicPort  = 443
	quicLasts = 3 * time.Minute
)

// quicCheckTargets speak QUIC. Two, so one that is down or filtered does not cost a server its QUIC.
var quicCheckTargets = []M.Socksaddr{
	M.ParseSocksaddr("www.google.com:443"),
	M.ParseSocksaddr("1.1.1.1:443"),
}

// refusedFlow is a refused QUIC flow: closed from the start. An error of the dial instead would be a failure of the server
// to the router, and a line in the log for every try of the application.
type refusedFlow struct{ to M.Socksaddr }

var (
	_ net.PacketConn = refusedFlow{}
	_ net.Conn       = refusedFlow{}
)

func (refusedFlow) ReadFrom([]byte) (int, net.Addr, error) { return 0, nil, net.ErrClosed }
func (refusedFlow) WriteTo([]byte, net.Addr) (int, error)  { return 0, net.ErrClosed }
func (refusedFlow) Read([]byte) (int, error)               { return 0, net.ErrClosed }
func (refusedFlow) Write([]byte) (int, error)              { return 0, net.ErrClosed }
func (refusedFlow) Close() error                           { return nil }
func (refusedFlow) LocalAddr() net.Addr                    { return &net.UDPAddr{} }
func (f refusedFlow) RemoteAddr() net.Addr                 { return f.to.UDPAddr() }
func (refusedFlow) SetDeadline(time.Time) error            { return nil }
func (refusedFlow) SetReadDeadline(time.Time) error        { return nil }
func (refusedFlow) SetWriteDeadline(time.Time) error       { return nil }

// quicCheck asks the targets through detour for the versions of QUIC they speak: nil when one answered.
func quicCheck(ctx context.Context, detour adapter.Outbound) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan error, len(quicCheckTargets))
	for _, target := range quicCheckTargets {
		go func() { results <- quicAnswers(ctx, detour, target) }()
	}
	var err error
	for range quicCheckTargets {
		if err = <-results; err == nil {
			return nil
		}
	}
	return err
}

func quicAnswers(ctx context.Context, detour adapter.Outbound, target M.Socksaddr) error {
	conn, err := detour.ListenPacket(ctx, target)
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	query, id := quicQuery()
	var to net.Addr = target
	if target.IsIP() {
		to = target.UDPAddr()
	}
	_, _ = conn.WriteTo(query, to)
	go func() {
		ticker := time.NewTicker(udpCheckResend)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_, _ = conn.WriteTo(query, to)
			}
		}
	}()
	buffer := make([]byte, 1500)
	for {
		n, _, err := conn.ReadFrom(buffer)
		if err != nil {
			return E.Cause(err, "no QUIC answer")
		}
		if quicVersions(buffer[:n], id) {
			return nil
		}
	}
}

// quicQuery is a packet of a version of QUIC nobody speaks, as long as a first packet has to be: a server answers it
// with the versions it does (RFC 9000, 6.1), with the connection id of the query. It opens no connection.
func quicQuery() (packet, id []byte) {
	packet = make([]byte, 1200)
	_, _ = rand.Read(packet[:32])
	packet[0] |= 0xc0
	copy(packet[1:], []byte{0x1a, 0x2a, 0x3a, 0x4a}) // reserved to be answered so (RFC 9000, 15)
	packet[5], packet[14] = 8, 8                     // the lengths of the two connection ids
	return packet, packet[15:23]
}

// quicVersions reports whether packet is the answer to the query whose source connection id is id.
func quicVersions(packet, id []byte) bool {
	return len(packet) >= 7+len(id) && packet[0]&0x80 != 0 && bytes.Equal(packet[1:5], make([]byte, 4)) &&
		int(packet[5]) == len(id) && bytes.Equal(packet[6:6+len(id)], id)
}
