package crownauto

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"time"

	"github.com/sagernet/sing-box/adapter"
	E "github.com/sagernet/sing/common/exceptions"
	M "github.com/sagernet/sing/common/metadata"
)

// udpCheckFunc checks the UDP of a server: nil when a datagram sent through detour was answered before the deadline of
// ctx.
type udpCheckFunc func(ctx context.Context, detour adapter.Outbound) error

// udpCheckTargets are asked by the UDP check: two public resolvers, so one that is down or filtered does not make a
// server's UDP look broken.
var udpCheckTargets = []M.Socksaddr{
	M.ParseSocksaddr("1.1.1.1:53"),
	M.ParseSocksaddr("8.8.8.8:53"),
}

// udpCheckResend is how often the query goes out again: a datagram may be lost on the way.
const udpCheckResend = time.Second

// dnsUDPCheck asks the resolvers for the address of a name through detour, over UDP, and takes any answer to the query
// as the proof that UDP works through the server. The answer itself is not read: only that it came, with the query's
// id.
func dnsUDPCheck(ctx context.Context, detour adapter.Outbound) error {
	conn, err := detour.ListenPacket(ctx, udpCheckTargets[0])
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	query, id := dnsQuery("www.gstatic.com")
	send := func() {
		for _, target := range udpCheckTargets {
			_, _ = conn.WriteTo(query, target.UDPAddr())
		}
	}
	send()
	// Sent again from a timer, not from the reads: a connection may not honour read deadlines.
	done := make(chan struct{})
	defer close(done)
	go func() {
		ticker := time.NewTicker(udpCheckResend)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				send()
			}
		}
	}()
	if d, ok := ctx.Deadline(); ok {
		_ = conn.SetReadDeadline(d)
	}
	buffer := make([]byte, 1500)
	for {
		n, _, err := conn.ReadFrom(buffer)
		if err == nil && n >= 12 && binary.BigEndian.Uint16(buffer) == id {
			return nil
		}
		if ctx.Err() != nil {
			return E.New("no UDP answer: ", ctx.Err())
		}
		if err != nil {
			return err
		}
	}
}

// dnsQuery is a DNS query for the A record of name, with a random id.
func dnsQuery(name string) ([]byte, uint16) {
	var idBytes [2]byte
	_, _ = rand.Read(idBytes[:])
	id := binary.BigEndian.Uint16(idBytes[:])
	q := make([]byte, 12, 12+len(name)+6)
	binary.BigEndian.PutUint16(q[0:], id)
	binary.BigEndian.PutUint16(q[2:], 0x0100) // a standard query, recursion desired
	binary.BigEndian.PutUint16(q[4:], 1)      // one question
	start := 0
	for i := 0; i <= len(name); i++ {
		if i == len(name) || name[i] == '.' {
			q = append(q, byte(i-start))
			q = append(q, name[start:i]...)
			start = i + 1
		}
	}
	q = append(q, 0, 0, 1, 0, 1) // the root, type A, class IN
	return q, id
}
