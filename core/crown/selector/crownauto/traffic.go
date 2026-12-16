package crownauto

import (
	"context"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ThroneCore/crown/selector"

	"github.com/sagernet/sing-box/adapter"
	E "github.com/sagernet/sing/common/exceptions"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

// stallAfter is how long traffic may go unanswered through a server before the server counts as silent (ADR 0013,
// «Соединения»: a stalled connection is a reason to check the server now). scanEvery is how often the connections are
// looked over.
const (
	stallAfter = 5 * time.Second
	scanEvery  = time.Second
	// A recently responsive server that keeps receiving requests is worth checking before the next watch.
	// An isolated slow request still gets the usual stallAfter.
	activeStallAfter = time.Second
	// clockStep is one step of the wall clock the waits are stamped with: on Windows it moves in steps of up to
	// 15.6 ms, so a look timed to the exact threshold may still see the wait a step short of it.
	clockStep = 16 * time.Millisecond
	// stallAgain is how often a UDP flow that still waits is reported again: the model checks the backups' UDP sooner
	// only while a flow proves it waits (selector.Params.UDPInterval), and a flow with nowhere to go waits for long.
	stallAgain = 30 * time.Second
)

// traffic watches the connections of the plain servers: when a connection sent something and nothing came back since,
// on any connection of its server, for stallAfter (sooner under load), the server is silent (selector.ConnStalled). A connection that waits
// while another of its server gets answers is a silent address, not a silent server: nothing is reported. TCP and UDP
// count apart: a connection waits on the answers of its own kind, since a server (or the network on the way) can carry
// one and drop the other. A UDP-only silence also checks the server's TCP: one check more, and no failure.
//
// An answer to what a TCP connection sent is a good result of its server (selector.ConnAnswered, reported by answers):
// it puts off the server's next watch, so traffic that answers spares the checks (#222).
type traffic struct {
	now func() time.Time
	// after is stallAfter, every is scanEvery, again is stallAgain: tests shorten them.
	after, every, again time.Duration
	access              sync.Mutex
	// servers by tag, kept while a connection of the server is open.
	servers map[string]*serverTraffic
}

type serverTraffic struct {
	tag string
	// lastTCPRead and lastUDPRead are the times (unix nanoseconds) of the last answer on a TCP connection and on a UDP
	// flow of the server. answered is when the latest wait of a TCP connection that an answer ended began: when what was
	// answered was sent.
	lastTCPRead, lastUDPRead, answered atomic.Int64
	// TCP requests for one page often use several connections. Count writes across them.
	lastTCPWrite atomic.Int64
	// Under traffic.access: the open connections, when the server was last reported silent, and the answered already
	// reported.
	conns                 map[*track]struct{}
	reported, reportedUDP time.Time
	reportedAnswer        int64
}

// track is one connection.
type track struct {
	t      *traffic
	udp    bool
	server atomic.Pointer[serverTraffic]
	// waitSince is when the connection sent something with no answer since (unix nanoseconds), zero when it is not
	// waiting.
	waitSince atomic.Int64
	// lastWrite tracks continued datagrams of this flow, also used for repeat reports.
	lastWrite atomic.Int64
	// reported is the waitSince already reported, reportedAt when, reportedFull whether that report
	// already reached t.after (vs an early active-stall report), under traffic.access.
	reported     int64
	reportedAt   time.Time
	reportedFull bool
}

func newTraffic(now func() time.Time) *traffic {
	return &traffic{now: now, after: stallAfter, every: scanEvery, again: stallAgain, servers: map[string]*serverTraffic{}}
}

// add starts watching a connection through server.
func (t *traffic) add(server string, udp bool) *track {
	tr := &track{t: t, udp: udp}
	t.access.Lock()
	tr.server.Store(t.serverLocked(server))
	tr.server.Load().conns[tr] = struct{}{}
	t.access.Unlock()
	return tr
}

func (t *traffic) serverLocked(tag string) *serverTraffic {
	s := t.servers[tag]
	if s == nil {
		s = &serverTraffic{tag: tag, conns: map[*track]struct{}{}}
		t.servers[tag] = s
	}
	return s
}

// remove stops watching tr; the server is forgotten with its last connection, once its answers are reported.
func (t *traffic) remove(tr *track) {
	t.access.Lock()
	t.unlinkLocked(tr)
	t.access.Unlock()
}

func (t *traffic) unlinkLocked(tr *track) {
	s := tr.server.Load()
	delete(s.conns, tr)
	t.forgetLocked(s)
}

// forgetLocked forgets s when it has no connections, no answer to report and no stall cooldown running: a connection
// that got its answer and closed before answers ran still counts, and the next connection of a server reported silent
// keeps its cooldown (scanStalls forgets the server once the cooldown is over).
func (t *traffic) forgetLocked(s *serverTraffic) {
	now := t.now()
	if len(s.conns) == 0 && s.answered.Load() <= s.reportedAnswer && t.servers[s.tag] == s &&
		now.Sub(s.reported) >= t.after && now.Sub(s.reportedUDP) >= t.after {
		delete(t.servers, s.tag)
	}
}

// moveTo moves tr to server: a UDP flow that opened again through another server waits for nothing yet.
func (t *traffic) moveTo(tr *track, server string) {
	t.access.Lock()
	t.unlinkLocked(tr)
	s := t.serverLocked(server)
	s.conns[tr] = struct{}{}
	tr.server.Store(s)
	tr.waitSince.Store(0)
	tr.lastWrite.Store(0)
	tr.reported, tr.reportedAt, tr.reportedFull = 0, time.Time{}, false
	t.access.Unlock()
}

// wrote: the connection sent something; it waits for an answer from now, unless it already waits since after the
// server's last answer of this protocol.
func (tr *track) wrote() {
	now := tr.t.now().UnixNano()
	s := tr.server.Load()
	var answered int64
	if tr.udp {
		tr.lastWrite.Store(now)
		answered = s.lastUDPRead.Load()
	} else {
		// An upload may outlive another connection's reply and subsequent wait.
		s.lastTCPWrite.Store(now)
		answered = s.lastTCPRead.Load()
	}
	if w := tr.waitSince.Load(); w == 0 {
		tr.waitSince.CompareAndSwap(0, now)
	} else if answered > w && now > w {
		// Another connection answered after w, which hides w in scanStalls; a later write on this
		// connection starts a fresh wait so it is not blinded forever if the whole server goes silent.
		tr.waitSince.CompareAndSwap(w, now)
	}
}

// read: an answer came.
func (tr *track) read() {
	now := tr.t.now().UnixNano()
	w := tr.waitSince.Swap(0)
	s := tr.server.Load()
	if tr.udp {
		s.lastUDPRead.Store(now)
		return
	}
	s.lastTCPRead.Store(now)
	// Only TCP answers are results of the server: its health is what its check (TCP) finds, its UDP has a flag of its
	// own.
	for w != 0 {
		last := s.answered.Load()
		if last >= w || s.answered.CompareAndSwap(last, w) {
			break
		}
	}
}

// scanStalls also returns when a new wait could reach both the fast threshold
// and the end of the cooldown. Another tab may write or answer between scans.
// Each protocol has its own cooldown: a slow TCP request must not delay a newly stalled UDP stream.
// A fast report only brings the check forward. It never shortens the cooldown or proves a failure.
func (t *traffic) scanStalls() ([]stall, time.Duration) {
	now := t.now()
	next := t.every
	t.access.Lock()
	defer t.access.Unlock()
	var list []stall
	for _, s := range t.servers {
		if len(s.conns) == 0 {
			t.forgetLocked(s)
			continue
		}
		lastTCPRead, lastUDPRead, lastTCPWrite := s.lastTCPRead.Load(), s.lastUDPRead.Load(), s.lastTCPWrite.Load()
		tcp, udp := stall{again: true}, stall{again: true}
		for tr := range s.conns {
			w := tr.waitSince.Load()
			if w == 0 {
				continue
			}
			// An answer in the same tick of the clock as the wait began is taken as before it: the clock of Windows is
			// coarse, and a wait that never ends is worse than one check too many.
			answered, sent, reported, st := lastTCPRead, lastTCPWrite, s.reported, &tcp
			if tr.udp {
				answered, sent, reported, st = lastUDPRead, tr.lastWrite.Load(), s.reportedUDP, &udp
			}
			if answered > w {
				continue
			}
			var cooldown time.Duration
			if !reported.IsZero() {
				cooldown = t.after - now.Sub(reported)
			}
			since := time.Unix(0, w)
			waited := now.Sub(since)
			after := t.after
			// A browser may pause between video segments. Keep the last reply relevant for
			// the normal stall window, or keep fast detection active while the server is
			// already stalling, requiring continued requests during the silence.
			recentAnswer := answered != 0 && w-answered <= int64(t.after)
			recentStall := !reported.IsZero() && w-reported.UnixNano() <= int64(2*t.after)
			if (recentAnswer || recentStall) && t.after > activeStallAfter {
				if delay := max(activeStallAfter-waited, cooldown); delay > 0 && w != tr.reported {
					next = min(next, delay)
				}
				if sent-w >= int64(activeStallAfter/2) {
					after = activeStallAfter
				}
			}
			if cooldown > 0 || waited < after {
				continue
			}
			repeat := w == tr.reported
			upgrade := repeat && !tr.reportedFull && waited >= t.after
			if repeat && !upgrade && !(tr.udp && now.Sub(tr.reportedAt) >= t.again && now.Sub(time.Unix(0, tr.lastWrite.Load())) < t.again) {
				continue
			}
			tr.reported, tr.reportedAt, tr.reportedFull = w, now, (repeat && tr.reportedFull) || waited >= t.after
			st.again = st.again && repeat && !upgrade
			if st.Since.IsZero() || since.Before(st.Since) {
				st.ConnStalled = selector.ConnStalled{Server: s.tag, UDP: tr.udp, Since: since}
			}
		}
		if !tcp.Since.IsZero() {
			s.reported = now
			list = append(list, tcp)
		}
		if !udp.Since.IsZero() {
			s.reportedUDP = now
			list = append(list, udp)
		}
	}
	slices.SortStableFunc(list, func(a, b stall) int { return strings.Compare(a.Server, b.Server) })
	return list, next
}

// answers are the servers whose TCP connections got an answer to what they sent since the last call, at most one per
// server (selector.ConnAnswered): Sent is when the latest answered wait began, At the last TCP answer of the server.
func (t *traffic) answers() []selector.ConnAnswered {
	t.access.Lock()
	defer t.access.Unlock()
	var list []selector.ConnAnswered
	for _, s := range t.servers {
		sent := s.answered.Load()
		if sent <= s.reportedAnswer {
			continue
		}
		s.reportedAnswer = sent
		at := max(s.lastTCPRead.Load(), sent)
		list = append(list, selector.ConnAnswered{Server: s.tag, Sent: time.Unix(0, sent), At: time.Unix(0, at)})
		t.forgetLocked(s)
	}
	slices.SortFunc(list, func(a, b selector.ConnAnswered) int { return strings.Compare(a.Server, b.Server) })
	return list
}

// stall is one report of stalls; again: every wait in it was reported before (a UDP flow that still waits).
type stall struct {
	selector.ConnStalled
	again bool
}

// trackedConn is a TCP connection of a plain server, watched for silence. It hides the connection from the copy's
// unwrapping, so every read and write passes here; Upstream still lets the router find what the connection can do
// (a handshake on the first write).
type trackedConn struct {
	net.Conn
	track *track
	once  sync.Once
}

func (c *trackedConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if n > 0 {
		c.track.read()
	}
	return n, err
}

func (c *trackedConn) Write(b []byte) (int, error) {
	if len(b) > 0 {
		c.track.wrote()
	}
	return c.Conn.Write(b)
}

func (c *trackedConn) Close() error {
	c.once.Do(func() { c.track.t.remove(c.track) })
	return c.Conn.Close()
}

func (c *trackedConn) Upstream() any { return c.Conn }

// udpFlow is a UDP flow of a plain server that can move: when its server fails, or its server's UDP breaks, it opens
// again through another server in place (ADR 0013: UDP opens again through the new server with the application's next
// packet). The application keeps its socket and sees answers from another external address; what it does with that is
// up to it. A flow is watched for silence like a TCP connection.
//
// Lock order: udpFlow.access, then runner.access, then traffic.access. Code under runner.access never takes
// udpFlow.access: it starts a move in a goroutine instead (keepFlowLocked, CloseConns, MoveUDP). ctx is the context of
// the routed connection the flow serves: it lives as long as the connection, and a move opens through it.
type udpFlow struct {
	group       *Outbound
	ctx         context.Context
	destination M.Socksaddr
	track       *track

	access sync.Mutex
	conn   net.PacketConn
	server string
	// gen counts the moves: a read or write that fails on a connection that was replaced meanwhile goes on.
	gen    int
	moving bool
	closed bool
	// again: a move was asked for while one ran; after it, the flow moves once more if it is still misplaced.
	again bool
	// The deadlines set, kept for the next connection.
	readDeadline, writeDeadline time.Time
}

var _ net.PacketConn = (*udpFlow)(nil)

func (f *udpFlow) current() (net.PacketConn, int, bool) {
	f.access.Lock()
	defer f.access.Unlock()
	return f.conn, f.gen, f.closed
}

// replaced reports whether the connection of gen was replaced by a move.
func (f *udpFlow) replaced(gen int) bool {
	f.access.Lock()
	defer f.access.Unlock()
	return f.gen != gen && !f.closed
}

func (f *udpFlow) ReadFrom(p []byte) (int, net.Addr, error) {
	for {
		conn, gen, closed := f.current()
		if closed {
			return 0, nil, net.ErrClosed
		}
		n, addr, err := conn.ReadFrom(p)
		if err != nil && f.replaced(gen) {
			continue
		}
		// An answer of the connection a move replaced is the old server's: it says nothing of the new one. Under
		// f.access, so no move slips in between.
		if err == nil {
			f.access.Lock()
			if f.gen == gen && !f.closed {
				f.track.read()
			}
			f.access.Unlock()
		}
		return n, addr, err
	}
}

func (f *udpFlow) WriteTo(p []byte, addr net.Addr) (int, error) {
	conn, gen, closed := f.current()
	if closed {
		return 0, net.ErrClosed
	}
	f.track.wrote()
	n, err := conn.WriteTo(p, addr)
	if err != nil && f.replaced(gen) {
		// Lost in the move, as a datagram may be.
		return len(p), nil
	}
	return n, err
}

func (f *udpFlow) Close() error {
	f.access.Lock()
	if f.closed {
		f.access.Unlock()
		return nil
	}
	f.closed = true
	conn, server := f.conn, f.server
	f.access.Unlock()
	f.group.runner.dropFlow(f.group.Tag(), server, f)
	f.track.t.remove(f.track)
	return conn.Close()
}

func (f *udpFlow) LocalAddr() net.Addr {
	conn, _, _ := f.current()
	return conn.LocalAddr()
}

func (f *udpFlow) SetDeadline(t time.Time) error {
	f.access.Lock()
	f.readDeadline, f.writeDeadline = t, t
	conn := f.conn
	f.access.Unlock()
	return conn.SetDeadline(t)
}

func (f *udpFlow) SetReadDeadline(t time.Time) error {
	f.access.Lock()
	f.readDeadline = t
	conn := f.conn
	f.access.Unlock()
	return conn.SetReadDeadline(t)
}

func (f *udpFlow) SetWriteDeadline(t time.Time) error {
	f.access.Lock()
	f.writeDeadline = t
	conn := f.conn
	f.access.Unlock()
	return conn.SetWriteDeadline(t)
}

// move opens the flow, while it is still on the server from, again through the server for UDP of its group, when that
// is another server than its own, and closes the old connection; with no other server it closes the flow (close: the
// server failed) or leaves it (MoveUDP). A MoveUDP never lands the flow on another server whose UDP is broken. It runs
// outside the runner's lock: opening may take a while.
func (f *udpFlow) move(from string, close bool) {
	f.access.Lock()
	if f.closed || f.server != from {
		f.access.Unlock()
		return
	}
	if f.moving {
		f.again = true
		f.access.Unlock()
		return
	}
	f.moving = true
	f.access.Unlock()
	defer func() {
		f.access.Lock()
		again, server := f.again && !f.closed, f.server
		f.again = false
		f.access.Unlock()
		if !again {
			return
		}
		// What asked meanwhile may be done already: only a flow still misplaced moves on.
		if move, close := f.group.runner.misplaced(f.group, server); move {
			go f.move(server, close)
		}
	}()

	tag, conn, err := f.group.openPacket(f.ctx, f.destination, from)
	if err == nil && !close && f.group.runner.udpBroken(tag) {
		conn.Close()
		conn, err = nil, E.New("no server with UDP but ", from)
	}
	f.access.Lock()
	f.moving = false
	if err != nil || f.closed {
		f.access.Unlock()
		if conn != nil {
			conn.Close()
		}
		if err != nil && close {
			f.Close()
		}
		return
	}
	old := f.conn
	if !f.readDeadline.IsZero() {
		_ = conn.SetReadDeadline(f.readDeadline)
	}
	if !f.writeDeadline.IsZero() {
		_ = conn.SetWriteDeadline(f.writeDeadline)
	}
	f.conn, f.server = conn, tag
	f.gen++
	// Kept under the new server before a Close can look for it there.
	f.group.runner.moveFlow(f.group.Tag(), from, tag, f)
	f.track.t.moveTo(f.track, tag)
	f.access.Unlock()
	f.group.logger.Info("crown-auto-selector: a UDP flow moved from ", from, " to ", tag)
	old.Close()
}

// openPacket opens a UDP connection to destination through the server for UDP of o, not through the server not, with
// the retries of a dial.
func (o *Outbound) openPacket(ctx context.Context, destination M.Socksaddr, not string) (string, net.PacketConn, error) {
	var (
		conn net.PacketConn
		skip []string
	)
	if not != "" {
		skip = []string{not}
	}
	tag, err := o.dial(ctx, N.NetworkUDP, skip, func(detour adapter.Outbound) (io.Closer, error) {
		var err error
		conn, err = detour.ListenPacket(ctx, destination)
		return conn, err
	})
	if err != nil {
		return "", nil, err
	}
	return tag, conn, nil
}
