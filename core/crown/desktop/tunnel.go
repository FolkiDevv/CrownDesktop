package desktop

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"ThroneCore/crown/desktop/connection"
	"ThroneCore/gen"
	"google.golang.org/protobuf/proto"
)

// The stand uses a single loopback listener. It never writes to the
// system proxy, DNS settings, default route or the user's configuration.
const standPort = 2081

type sample struct {
	seconds, rx, tx uint64
}

type control struct {
	conn net.Conn
	id   uint32
}

func (c *control) request(method string, in, out proto.Message) error {
	c.id++
	if err := call(c.conn, c.id, method, in, out, 1<<20); err != nil {
		return err
	}
	if resp, ok := out.(*gen.ErrorResp); ok && resp.GetError() != "" {
		// The message may contain the config, credentials or URLs.
		return errors.New("core rejected " + method)
	}
	return nil
}

func (c *control) load(ctx context.Context, config []byte) error {
	req := &gen.LoadConfigReq{
		CoreConfig:       proto.String(string(config)),
		NeedXray:         proto.Bool(false),
		NeedExtraProcess: proto.Bool(false),
		DisableStats:     proto.Bool(false),
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := c.request("CheckConfig", req, &gen.ErrorResp{}); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// The stand uses none of the optional fields of PrepareStartRequest.
	// Its empty protobuf encoding avoids linking the server implementation.
	if err := c.request("CrownPrepareStart", &gen.EmptyReq{}, &gen.EmptyResp{}); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return c.request("Start", req, &gen.ErrorResp{})
}

// The manager owns shutdown and watches the lifetime of the exact child.
// The caller reads counters on the same sequential pipe until disconnect.
type proxyCore struct {
	open   func(context.Context) (*core, error)
	check  func(context.Context, uint16) error
	active *proxySession
}

type proxySession struct {
	*control
	child *core
	done  chan error
}

func (s *proxySession) Done() <-chan error { return s.done }

func (s *proxySession) Stop(ctx context.Context) error {
	if s.child != nil && s.child.child != nil {
		s.child.watch.stop()
	}
	// A refused Stop still requires termination. Only report success
	// after Wait confirms that our child can no longer own the port.
	interrupt := context.AfterFunc(ctx, func() { _ = s.conn.Close() })
	defer interrupt()
	_ = s.request("Stop", &gen.EmptyReq{}, &gen.ErrorResp{})
	if s.child != nil && s.child.child != nil {
		s.child.close()
	} else {
		_ = s.conn.Close()
	}
	return nil
}

func (p *proxyCore) Start(ctx context.Context, _ uint64, r *connection.Request) (connection.Session, error) {
	if r.Mode != connection.ModeProxyOnly || r.KillSwitch || r.Listener != (connection.Listener{Host: listenAddr, Port: standPort}) {
		return nil, connection.ErrUnsupported
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ch, err := p.open(ctx)
	if err != nil {
		return nil, err
	}
	// Connect's context expires when Start has returned. Stop listening
	// to cancellation before transferring ownership to the session.
	interrupt := context.AfterFunc(ctx, func() { _ = ch.conn.Close() })
	c := &control{ch.conn, 1}
	if err = c.load(ctx, r.Config); err == nil {
		err = p.check(ctx, r.Listener.Port)
	}
	if !interrupt() || ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		ch.close()
		return nil, err
	}
	s := &proxySession{control: c, child: ch, done: make(chan error)}
	go func() {
		<-ch.done
		_ = ch.conn.Close()
		close(s.done)
	}()
	p.active = s
	return s, nil
}

func runTunnel(ctx context.Context, bin, private string, config []byte, updates chan<- sample) error {
	p := &proxyCore{
		open:  func(ctx context.Context) (*core, error) { return startCoreContext(ctx, bin, private) },
		check: verifyPath,
	}
	return runProxy(ctx, p, config, updates)
}

func runProxy(ctx context.Context, p *proxyCore, config []byte, updates chan<- sample) (err error) {
	manager := connection.New(connection.Config{Core: p})
	req := connection.Request{Mode: connection.ModeProxyOnly, Interactive: true,
		Listener: connection.Listener{Host: listenAddr, Port: standPort}, Config: config}
	if err = manager.Connect(ctx, req); err != nil {
		return err
	}
	defer func() {
		stop, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		err = errors.Join(err, manager.Disconnect(stop))
	}()
	return p.active.stream(ctx, updates)
}

func (c *proxySession) stream(ctx context.Context, updates chan<- sample) error {
	start := time.Now()
	previous := start
	select {
	case updates <- sample{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-c.done:
			return errors.New("core exited")
		case <-tick.C:
			var counters gen.QueryStatsResp
			if err := c.request("QueryStats", &gen.EmptyReq{}, &counters); err != nil {
				return err
			}
			// TotalOutbound consumes its counters on each successful read.
			now := time.Now()
			elapsed := now.Sub(previous)
			previous = now
			rate := func(values map[string]int64) uint64 {
				var total uint64
				for _, v := range values {
					if v > 0 {
						total += uint64(v)
					}
				}
				return uint64(float64(total) / elapsed.Seconds())
			}
			s := sample{uint64(now.Sub(start) / time.Second), rate(counters.GetDowns()), rate(counters.GetUps())}
			select {
			case updates <- s:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
}

// Both ends of the synthetic Shadowsocks stand run in the same VM. A
// successful Start only establishes a listener. Require an unpredictable
// response from an ephemeral origin reached through that listener as well.
// Explicit ProxyURL is essential even for 127.0.0.1. No direct retries.
func verifyPath(ctx context.Context, port uint16) error {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer ln.Close()
	challenge := rand.Text()
	origin := &http.Server{
		ReadHeaderTimeout: timeout,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" || r.URL.Path != "/crown-stand-check" {
				http.NotFound(w, r)
				return
			}
			_, _ = io.WriteString(w, challenge)
		}),
	}
	go func() { _ = origin.Serve(ln) }()
	defer origin.Close()

	proxy := &url.URL{Scheme: "http", Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port)))}
	client := &http.Client{
		Timeout:       timeout,
		Transport:     &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+ln.Addr().String()+"/crown-stand-check", nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, int64(len(challenge)+1)))
	if err != nil || res.StatusCode != http.StatusOK || string(body) != challenge {
		return errors.New("stand path not verified")
	}
	return nil
}
