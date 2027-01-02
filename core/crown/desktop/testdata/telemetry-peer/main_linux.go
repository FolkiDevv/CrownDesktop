// Linux test peer for one isolated desktop IPC session. No dispatcher,
// sender startup, device discovery, subscription fetch or profile access.
package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"ThroneCore/crown/api"
	"ThroneCore/crown/telemetry"
	"ThroneCore/gen"
	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/proto"
)

const (
	ownerURL      = "http://one.example.test/sub/a"
	flowMachineID = "0123456789aBcDeF0123456789abcdef"
	// Only the empty queue and one fixture identity are ever exported.
	stateLimit = 4096
)

func main() {
	log.SetOutput(io.Discard)
	uid, parent := os.Getuid(), os.Getppid()
	name := os.Getenv("THRONE_CORE_SOCKET")
	if len(os.Args) != 1 || uid <= 0 || uid != os.Geteuid() || parent <= 1 ||
		!privateSocket(name, uid) || !isolated() {
		os.Exit(1)
	}
	dialer := net.Dialer{Timeout: 3 * time.Second}
	conn, err := dialer.DialContext(context.Background(), "unix", name)
	if err != nil {
		os.Exit(1)
	}
	c, ok := conn.(*net.UnixConn)
	if !ok || !parentSocket(c, uid, parent) {
		conn.Close()
		os.Exit(1)
	}
	if !serve(c) {
		os.Exit(1)
	}
}

func isolated() bool {
	nnp, err := unix.PrctlRetInt(unix.PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0)
	if err != nil || nnp != 1 {
		return false
	}
	mode, err := unix.PrctlRetInt(unix.PR_GET_SECCOMP, 0, 0, 0, 0)
	if err != nil || mode != unix.SECCOMP_MODE_FILTER {
		return false
	}
	for _, family := range []int{unix.AF_INET, unix.AF_INET6} {
		for _, kind := range []int{unix.SOCK_STREAM, unix.SOCK_DGRAM} {
			fd, err := unix.Socket(family, kind|unix.SOCK_CLOEXEC, 0)
			if err == nil {
				unix.Close(fd)
				return false
			}
			if err != unix.EPERM && err != unix.EACCES {
				return false
			}
		}
	}
	return true
}

func privateSocket(name string, uid int) bool {
	dir := "/tmp/crown-telemetry-ipc-" + strconv.Itoa(uid)
	base := filepath.Base(name)
	if name != dir+"/"+base || len(base) != 26 || strings.Trim(base, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
		return false
	}
	var st unix.Stat_t
	return unix.Lstat("/tmp", &st) == nil && st.Mode&unix.S_IFMT == unix.S_IFDIR &&
		unix.Lstat(dir, &st) == nil && int(st.Uid) == uid && st.Mode&(unix.S_IFMT|07777) == unix.S_IFDIR|0700 &&
		unix.Lstat(name, &st) == nil && int(st.Uid) == uid && st.Mode&unix.S_IFMT == unix.S_IFSOCK && st.Nlink == 1
}

func parentSocket(c *net.UnixConn, uid, parent int) bool {
	raw, err := c.SyscallConn()
	if err != nil {
		return false
	}
	ok := false
	err = raw.Control(func(fd uintptr) {
		cred, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		ok = err == nil && int(cred.Uid) == uid && int(cred.Pid) == parent
	})
	return err == nil && ok && os.Getppid() == parent
}

func device() *telemetry.Telemetry {
	cfg := telemetry.Config{URL: "https://127.0.0.1:4141", DomainHashes: []string{telemetry.DomainHash("one.example.test")}}
	return telemetry.NewAt(cfg, time.Now, func() int64 { return 123 }, func() telemetry.NetContext { return telemetry.NetContext{} })
}

func register(d *telemetry.Telemetry) bool {
	return d.SetDevice([]telemetry.Subscription{{URL: ownerURL, HWID: flowMachineID}}, telemetry.Device{AppVersion: "synthetic"})
}

// A reopened fixture must carry the single synthetic pair and no events.
// The stored switch alone never counts as a live registration.
func restore(d *telemetry.Telemetry, state []byte) bool {
	if len(state) > stateLimit || d.RestoreState(state) != nil || d.Enabled() {
		return false
	}
	if len(state) == 0 {
		return true
	}
	pairs := d.Pairs()
	return d.OnSince() > 0 && d.Status().PendingEvents == 0 && len(pairs) == 1 &&
		pairs[0] == (telemetry.Identity{Sub: telemetry.SubHash("a"), HWID: flowMachineID})
}

// Consume exactly the coordinator's current bounded, sequential request IDs.
// Only the export long poll may wait, so it must not block a score or status.
func request(c io.Reader, id uint32) (proto.Message, error) {
	var h [6]byte
	if _, err := io.ReadFull(c, h[:]); err != nil {
		return nil, err
	}
	n := binary.LittleEndian.Uint16(h[4:])
	if binary.LittleEndian.Uint32(h[:]) != id || n == 0 || n > 40 {
		return nil, io.ErrUnexpectedEOF
	}
	name := make([]byte, n)
	if _, err := io.ReadFull(c, name); err != nil {
		return nil, io.ErrUnexpectedEOF
	}
	var in proto.Message
	var limit uint32
	switch string(name) {
	case "IsPrivileged":
		in = &gen.EmptyReq{}
	case "CrownTelemetryRestoreState":
		in, limit = &api.TelemetryRestoreStateRequest{}, stateLimit+16
	case "CrownTelemetrySetDevice":
		in, limit = &api.TelemetrySetDeviceRequest{}, 256
	case "CrownTelemetryExportState":
		in, limit = &api.TelemetryExportStateRequest{}, 32
	case "CrownTelemetryStatus":
		in = &api.TelemetryStatusRequest{}
	case "CrownTelemetryRemoteHistory":
		in = &api.TelemetryRemoteHistoryRequest{}
	case "CrownTelemetryRunner":
		in, limit = &api.TelemetryRunnerRequest{}, 128
	default:
		return nil, io.ErrUnexpectedEOF
	}
	var size uint32
	if binary.Read(c, binary.LittleEndian, &size) != nil || size > limit {
		return nil, io.ErrUnexpectedEOF
	}
	body := make([]byte, size)
	decoder := proto.UnmarshalOptions{RecursionLimit: 8}
	if _, err := io.ReadFull(c, body); err != nil || decoder.Unmarshal(body, in) != nil || len(in.ProtoReflect().GetUnknown()) != 0 {
		return nil, io.ErrUnexpectedEOF
	}
	canonical, err := proto.Marshal(in)
	if err != nil || !bytes.Equal(canonical, body) {
		return nil, io.ErrUnexpectedEOF
	}
	return in, nil
}

func serve(c *net.UnixConn) bool {
	ctx, cancel := context.WithCancel(context.Background())
	var pending sync.WaitGroup
	defer func() {
		cancel()
		c.Close()
		pending.Wait()
	}()
	var writes sync.Mutex
	reply := func(id uint32, msg proto.Message) bool {
		body, err := proto.Marshal(msg)
		if err != nil || len(body) > stateLimit+32 {
			return false
		}
		frame := binary.LittleEndian.AppendUint32(nil, id)
		frame = append(frame, 0)
		frame = binary.LittleEndian.AppendUint32(frame, uint32(len(body)))
		frame = append(frame, body...)
		writes.Lock()
		defer writes.Unlock()
		if c.SetWriteDeadline(time.Now().Add(3*time.Second)) != nil {
			return false
		}
		n, err := c.Write(frame)
		return err == nil && n == len(frame)
	}
	d := device()
	exports := make(chan struct{}, 8)
	var best int32
	renamed, restored := false, false
	for id := uint32(1); id != 0; id++ {
		if c.SetReadDeadline(time.Now().Add(time.Minute)) != nil {
			return false
		}
		in, err := request(c, id)
		if err != nil {
			return err == io.EOF && renamed && !restored
		}
		var out proto.Message
		switch r := in.(type) {
		case *gen.EmptyReq:
			if id != 1 {
				return false
			}
			off, pid := false, int32(os.Getpid())
			out = &gen.IsPrivilegedResponse{HasPrivilege: &off, CorePid: &pid}
		case *api.TelemetryRestoreStateRequest:
			if id != 2 || !restore(d, r.State) {
				return false
			}
			restored = len(r.State) > 0
			out = &api.TelemetryRestoreStateResponse{}
		case *api.TelemetrySetDeviceRequest:
			want := &api.TelemetrySetDeviceRequest{AppVersion: "synthetic", Subscriptions: []*api.TelemetrySubscription{{Url: ownerURL, Hwid: flowMachineID}}}
			since := d.OnSince()
			if id != 3 || !proto.Equal(r, want) || !register(d) || since != 0 && since != d.OnSince() {
				return false
			}
			out = &api.TelemetrySetDeviceResponse{Enabled: true}
		default:
			if !d.Enabled() {
				return false
			}
			switch r := in.(type) {
			case *api.TelemetryExportStateRequest:
				wait := time.Duration(r.WaitMs) * time.Millisecond
				if wait < 0 || wait > telemetry.MaxStateWait || r.KnownRevision < -1 {
					return false
				}
				select {
				case exports <- struct{}{}:
				default:
					return false
				}
				pending.Go(func() {
					defer func() { <-exports }()
					rev, state, err := d.ExportState(ctx, r.KnownRevision, wait)
					if err != nil || len(state) == 0 || len(state) > stateLimit || !reply(id, &api.TelemetryState{Revision: rev, State: state}) {
						c.Close()
					}
				})
				continue
			case *api.TelemetryStatusRequest:
				out = &api.TelemetryStatus{Enabled: d.Status().Enabled}
			case *api.TelemetryRemoteHistoryRequest:
				out = &api.TelemetryRemoteHistory{}
			case *api.TelemetryRunnerRequest:
				switch {
				case best == 0 && r.Score >= 1 && r.Score <= 90 && r.Nickname == "":
					// The stale grant probe (91) cannot be a new course.
					best = r.Score
				case best > 0 && !renamed && r.Score == 0 && r.Nickname == "runner2":
					renamed = true
				case restored && renamed && r.Score == 0 && r.Nickname == "":
					// Exit during the next outstanding leaderboard read.
					return true
				default:
					return false
				}
				name := "Test"
				if renamed {
					name = "runner2"
				}
				board := &api.TelemetryRunnerBoard{
					Best: best, Rank: 1, Nickname: name,
					Top: []int32{best}, Nicknames: []string{name},
				}
				// A restored session keeps its position and the higher row.
				if restored {
					board.Rank = 2
					board.Top, board.Nicknames = []int32{best + 5, best}, []string{"Лидер", name}
				}
				out = board
			default:
				return false
			}
		}
		if !reply(id, out) {
			return false
		}
	}
	return false
}
