package desktop

import (
	"bufio"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ThroneCore/internal/ipc"
)

type owner struct {
	lock *os.File
	net.Listener
}

func (o *owner) close() {
	o.Listener.Close()
	o.lock.Close()
}

// A kernel lock survives stale files, but not a dead owner. Publish a fresh
// random endpoint and the PID for ConnectIPC's server check on every launch.
func claim(dir, action string) (*owner, error) {
	f, err := os.OpenFile(filepath.Join(dir, "owner"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	owned, err := tryLock(f)
	if err != nil {
		f.Close()
		return nil, err
	}
	if !owned {
		defer f.Close()
		return nil, forward(f, dir, action)
	}
	if action == "QUIT" {
		f.Close()
		return nil, errors.New("no running coordinator")
	}
	token := rand.Text()
	ln, err := listen(address(dir, token))
	if err != nil {
		f.Close()
		return nil, err
	}
	o := &owner{f, ln}
	if err = f.Truncate(0); err == nil {
		_, err = fmt.Fprintf(f, "%d %s\n", os.Getpid(), token)
	}
	if err != nil {
		o.close()
		return nil, err
	}
	return o, nil
}

func forward(f *os.File, dir, action string) error {
	for until := time.Now().Add(timeout); time.Now().Before(until); time.Sleep(50 * time.Millisecond) {
		var b [96]byte
		n, _ := f.ReadAt(b[:], 0)
		var pid int
		var token string
		if n == 0 || b[n-1] != '\n' {
			continue
		}
		if _, err := fmt.Sscan(string(b[:n]), &pid, &token); err != nil || pid <= 0 || len(token) != len(rand.Text()) || !filepath.IsLocal(token) {
			continue
		}
		c, err := ipc.ConnectIPC(address(dir, token), pid)
		if err != nil {
			continue
		}
		defer c.Close()
		if err = c.SetDeadline(time.Now().Add(3 * timeout)); err != nil {
			return err
		}
		if action == "SHOW" {
			allowUIForeground(pid)
		}
		if _, err = io.WriteString(c, action+"\n"); err != nil {
			return err
		}
		line, err := bufio.NewReader(c).ReadSlice('\n')
		if err == nil && string(line) == "OK\n" {
			return nil
		}
		return errors.New("activation not confirmed")
	}
	return errors.New("coordinator unavailable")
}

func validAction(s string) bool {
	switch s {
	case "QUIT", "TRAY", "SHOW":
		return true
	}
	if len(s) > 4095 || !strings.HasPrefix(s, "crown://") || strings.ContainsAny(s, "\r\n\x00") {
		return false
	}
	u, err := url.Parse(s)
	return err == nil && u.Host != ""
}

type activation struct {
	action string
	ack    chan struct{}
}

func (o *owner) accept(actions chan<- activation) {
	o.acceptWithGuard(actions, nil)
}

func (o *owner) acceptWithGuard(actions chan<- activation, guard *welcomeGuard) {
	defer close(actions)
	for {
		c, err := o.Accept()
		if err != nil {
			return
		}
		// Revoke before even parsing the activation or waiting on the owner.
		guard.revoke()
		activate(c, actions)
		c.Close()
	}
}

func activate(c net.Conn, actions chan<- activation) {
	if c.SetDeadline(time.Now().Add(timeout)) != nil {
		return
	}
	b, err := bufio.NewReaderSize(c, 4096).ReadSlice('\n')
	if err != nil {
		return
	}
	action := string(b[:len(b)-1])
	if !validAction(action) {
		return
	}
	a := activation{action, make(chan struct{})}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case actions <- a:
	case <-timer.C:
		return
	}
	select {
	case <-a.ack:
		_, _ = io.WriteString(c, "OK\n")
	case <-timer.C:
	}
}
