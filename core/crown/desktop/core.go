// Package desktop manages the unprivileged coordinator's private child processes.
package desktop

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"ThroneCore/gen"
	"google.golang.org/protobuf/proto"
)

const timeout = 5 * time.Second

func sibling(dir, name string) *exec.Cmd {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	cmd := exec.Command(filepath.Join(dir, name))
	cmd.Dir = dir
	// Never forward the coordinator's environment (API keys, debug, elevation,
	// guard identity or another process's THRONE_CORE_SOCKET).
	cmd.Env = []string{}
	for _, key := range []string{"SystemRoot", "HOME", "TMPDIR", "TEMP", "TMP"} {
		if value, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	return cmd
}

type child struct {
	process  *os.Process
	done     chan struct{}
	watch    *coreCrashWatch
	exitCode int // Read only after done closes. Zero also covers no process state.
}

func start(cmd *exec.Cmd) (*child, error) {
	return startWatching(cmd, nil)
}

// Never replace an existing stderr owner. Only a watched process needs
// a deadline for descendants that keep the stderr pipe open after exit.
func attachCoreWatch(cmd *exec.Cmd, watch *coreCrashWatch) *coreCrashWatch {
	if watch == nil {
		return nil
	}
	if cmd.Stderr != nil {
		watch.stop()
		return nil
	}
	cmd.Stderr = watch
	cmd.WaitDelay = 250 * time.Millisecond
	return watch
}

func startWatching(cmd *exec.Cmd, watch *coreCrashWatch) (*child, error) {
	watch = attachCoreWatch(cmd, watch)
	if err := cmd.Start(); err != nil {
		watch.stop()
		return nil, err
	}
	ch := &child{process: cmd.Process, done: make(chan struct{}), watch: watch}
	go func() {
		_ = cmd.Wait()
		if cmd.ProcessState != nil {
			ch.exitCode = cmd.ProcessState.ExitCode()
			watch.finish(int32(ch.exitCode))
		} else {
			watch.stop()
		}
		close(ch.done)
	}()
	return ch, nil
}

func (ch *child) stop() {
	ch.stopAfter(time.Second)
}

func (ch *child) stopAfter(grace time.Duration) {
	ch.watch.stop()
	select {
	case <-ch.done:
	case <-time.After(grace):
		_ = ch.process.Kill()
		<-ch.done
	}
}

type core struct {
	*child
	conn     net.Conn
	plainTun bool
}

func (c *core) close() {
	c.watch.stop()
	c.conn.Close()
	if runtime.GOOS == "linux" && c.plainTun {
		// exitCore starts its five-second deadline only after observing EOF.
		c.stopAfter(6 * time.Second)
		return
	}
	c.stop()
}

func startCore(dir, private string) (*core, error) {
	return startCoreContext(context.Background(), dir, private)
}

func startCoreContext(ctx context.Context, dir, private string) (*core, error) {
	return startCoreIdentity(ctx, dir, private, false)
}

// Only the protected launcher may opt in after verifying the guard.
// Never inherit the coordinator's own THRONE_GUARD setting.
func startCoreIdentity(ctx context.Context, dir, private string, guarded bool) (*core, error) {
	return startCoreWithWatch(ctx, dir, private, guarded, nil)
}

func startCoreWithWatch(ctx context.Context, dir, private string, guarded bool, watch *coreCrashWatch) (*core, error) {
	if guarded {
		watch.stop()
		watch = nil
	}
	if err := ctx.Err(); err != nil {
		watch.stop()
		return nil, err
	}
	name := address(private, rand.Text())
	ln, err := listen(name)
	if err != nil {
		watch.stop()
		return nil, err
	}
	defer ln.Close()
	cmd := sibling(dir, "ThroneCore")
	if guarded {
		cmd.Env = append(cmd.Env, "THRONE_GUARD=1")
	}
	cmd.Env = append(cmd.Env, "THRONE_CORE_SOCKET="+name)
	ch, err := startWatching(cmd, watch)
	if err != nil {
		return nil, err
	}
	// A timeout can race Accept. Don't strand an accepted connection in that case.
	accepted := make(chan net.Conn)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			conn, err := ln.Accept()
			if err == nil {
				if pid, e := peerPID(conn); e != nil || pid != ch.process.Pid {
					conn.Close()
					continue
				}
			}
			select {
			case accepted <- conn:
			case <-stop:
				if conn != nil {
					conn.Close()
				}
			}
			return
		}
	}()
	select {
	case conn := <-accepted:
		if conn != nil {
			c := &core{child: ch, conn: conn}
			interrupt := context.AfterFunc(ctx, func() { ch.watch.stop(); _ = conn.Close() })
			privileged, err := privileges(conn, ch.process.Pid)
			if !interrupt() || ctx.Err() != nil {
				c.close()
				return nil, ctx.Err()
			}
			if err != nil {
				c.close()
				return nil, err
			}
			log.Printf("core verified pid=%d privileged=%t", ch.process.Pid, privileged)
			return c, nil
		}
	case <-ch.done:
	case <-ctx.Done():
		ch.stop()
		return nil, ctx.Err()
	case <-time.After(2 * timeout):
	}
	ch.stop()
	return nil, errors.New("core failed to connect")
}

func privileges(conn net.Conn, pid int) (bool, error) {
	var reply gen.IsPrivilegedResponse
	if err := call(conn, 1, "IsPrivileged", &gen.EmptyReq{}, &reply, 4096); err != nil {
		return false, err
	}
	if int(reply.GetCorePid()) != pid || reply.HasPrivilege == nil {
		return false, fmt.Errorf("invalid privilege report for pid %d", pid)
	}
	return reply.GetHasPrivilege(), nil
}

// The dispatcher protocol (internal/rpc/dispatch.go) is sequential here.
// On any framing error the caller discards the connection and the child.
func call(conn net.Conn, id uint32, method string, in, out proto.Message, limit uint32) error {
	body, err := proto.Marshal(in)
	if err != nil {
		return err
	}
	if len(body) > 4<<20 || len(method) > 255 {
		return errors.New("oversize core request")
	}
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		return err
	}
	defer conn.SetDeadline(time.Time{})
	req := binary.LittleEndian.AppendUint32(nil, id)
	req = binary.LittleEndian.AppendUint16(req, uint16(len(method)))
	req = append(req, method...)
	req = binary.LittleEndian.AppendUint32(req, uint32(len(body)))
	req = append(req, body...)
	if _, err := conn.Write(req); err != nil {
		return err
	}
	var header [9]byte
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		return err
	}
	n := binary.LittleEndian.Uint32(header[5:])
	if binary.LittleEndian.Uint32(header[:4]) != id || header[4] != 0 || n > limit {
		return errors.New("bad core response header")
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(conn, payload); err != nil {
		return err
	}
	return proto.Unmarshal(payload, out)
}
