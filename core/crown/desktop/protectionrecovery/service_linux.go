package protectionrecovery

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

const (
	runtimeDir = "/run/crown-recovery"
	socket     = runtimeDir + "/control"
	state      = runtimeDir + "/session"
	install    = "/usr/lib/crown/"
	ownerExe   = install + "Crown"
	coreExe    = install + "ThroneCore"
	helperExe  = install + "CrownRecovery"
)

func secure(path string, kind os.FileMode) bool {
	for p := path; ; p = filepath.Dir(p) {
		fi, err := os.Lstat(p)
		mask := os.FileMode(0022)
		// A non-root owner needs group write permission on the socket only.
		if p == path && kind == os.ModeSocket {
			mask = 0002
		}
		if err != nil || fi.Mode().Perm()&mask != 0 {
			return false
		}
		stat, ok := fi.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != 0 {
			return false
		}
		if p == path {
			if fi.Mode().Type() != kind || kind != os.ModeDir && stat.Nlink != 1 {
				return false
			}
		} else if !fi.IsDir() {
			return false
		}
		if p == "/" {
			return true
		}
	}
}

func peer(c *net.UnixConn) (*unix.Ucred, error) {
	fd, err := c.SyscallConn()
	if err != nil {
		return nil, errUnsafe
	}
	var cred *unix.Ucred
	if fd.Control(func(n uintptr) { cred, err = unix.GetsockoptUcred(int(n), unix.SOL_SOCKET, unix.SO_PEERCRED) }) != nil || err != nil || cred == nil || cred.Pid <= 1 {
		return nil, errUnsafe
	}
	return cred, nil
}

func open(ctx context.Context) (*Watch, error) {
	if approved() == nil || !secure(socket, os.ModeSocket) || !secure(helperExe, 0) {
		return nil, errUnsafe
	}
	c, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	if err != nil {
		return nil, errUnsafe
	}
	cred, err := peer(c.(*net.UnixConn))
	if err != nil || cred.Uid != 0 || !secure(socket, os.ModeSocket) {
		c.Close()
		return nil, errUnsafe
	}
	return watch(c), nil
}

func Recover(ctx context.Context) error {
	w, err := open(ctx)
	if err != nil {
		return err
	}
	defer w.conn.Close()
	return w.call(ctx, frame{recoverOld})
}

func Prepare(ctx context.Context, p Plan) (*Watch, error) {
	w, err := open(ctx)
	if err != nil {
		return nil, err
	}
	if err = w.call(ctx, prepareRequest(p)); err != nil {
		w.conn.Close()
		return nil, err
	}
	return w, nil
}

type disk struct{ dir *os.File }

func (d disk) intact() bool {
	if !secure(runtimeDir, os.ModeDir) {
		return false
	}
	old, err := d.dir.Stat()
	if err != nil {
		return false
	}
	now, err := os.Stat(runtimeDir)
	return err == nil && os.SameFile(old, now)
}
func (d disk) load() (*record, error) {
	if !d.intact() {
		return nil, errUnsafe
	}
	fi, err := os.Lstat(state)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !secure(state, 0) || fi.Mode().Perm() != 0600 || fi.Size() > 8192 {
		return nil, errUnsafe
	}
	raw, err := os.ReadFile(state)
	if err != nil {
		return nil, errUnsafe
	}
	return decodeRecord(raw)
}
func (d disk) save(r record) error {
	if _, err := d.load(); err != nil {
		return errUnsafe
	}
	f, err := os.CreateTemp(runtimeDir, ".pending-")
	if err != nil {
		return errUnsafe
	}
	defer os.Remove(f.Name())
	raw, err := encodeRecord(r)
	if err == nil {
		_, err = f.Write(raw)
	}
	if err == nil {
		err = f.Sync()
	}
	if f.Close() != nil || err != nil || !d.intact() || os.Rename(f.Name(), state) != nil {
		return errUnsafe
	}
	return d.dir.Sync()
}
func (d disk) clear() error {
	if !d.intact() || !secure(state, 0) || os.Remove(state) != nil {
		return errUnsafe
	}
	return d.dir.Sync()
}

func proc(pid int, file string) string { return fmt.Sprintf("/proc/%d/%s", pid, file) }
func identity(pid int) (process, int, error) {
	raw, err := os.ReadFile(proc(pid, "stat"))
	if err != nil {
		return process{}, 0, err
	}
	end := bytes.LastIndexByte(raw, ')')
	if end < 0 {
		return process{}, 0, errUnsafe
	}
	fields := strings.Fields(string(raw[end+1:]))
	if len(fields) < 20 {
		return process{}, 0, errUnsafe
	}
	start, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil || start == 0 {
		return process{}, 0, errUnsafe
	}
	parent, err := strconv.Atoi(fields[1])
	return process{pid, start}, parent, err
}

func sameFile(a, b string) bool {
	first, err := os.Stat(a)
	if err != nil {
		return false
	}
	second, err := os.Stat(b)
	return err == nil && os.SameFile(first, second)
}

func verifiedProcess(pid int, path string, uid uint32, guarded bool) bool {
	if !sameFile(proc(pid, "exe"), path) || !sameFile(proc(pid, "ns/net"), "/proc/self/ns/net") ||
		!sameFile(proc(pid, "ns/user"), "/proc/self/ns/user") || !sameFile(proc(pid, "ns/mnt"), "/proc/self/ns/mnt") {
		return false
	}
	status, err := os.ReadFile(proc(pid, "status"))
	if err != nil {
		return false
	}
	user, group := false, false
	for line := range strings.Lines(string(status)) {
		f := strings.Fields(line)
		if len(f) != 5 {
			continue
		}
		switch f[0] {
		case "Uid:":
			user = f[1] == strconv.FormatUint(uint64(uid), 10)
		case "Gid:":
			const gid = 0x7448524F // internal/guard.GID, effective and filesystem group
			group = !guarded || f[2] == strconv.Itoa(gid) && f[4] == f[2]
		}
	}
	return user && group
}

type linuxSystem struct {
	disk
	q        *qualification
	owner    process
	uid      uint32
	guardPID int
	files    map[string]os.FileInfo
}

func (l *linuxSystem) trusted() bool {
	if !l.intact() {
		return false
	}
	for path, old := range l.files {
		now, err := os.Lstat(path)
		if err != nil || !secure(path, 0) || !os.SameFile(old, now) || old.Size() != now.Size() || old.ModTime() != now.ModTime() || old.Mode() != now.Mode() {
			return false
		}
	}
	return true
}
func (l *linuxSystem) ownerLive() bool {
	p, _, err := identity(l.owner.PID)
	return err == nil && p == l.owner && l.trusted() && verifiedProcess(p.PID, ownerExe, l.uid, false)
}
func (l *linuxSystem) child(pid int, guard bool) (process, error) {
	p, parent, err := identity(pid)
	if err != nil || parent != l.owner.PID || !l.ownerLive() || !verifiedProcess(pid, coreExe, l.uid, !guard && l.q.Plan.Guard) {
		return process{}, errUnsafe
	}
	cmd, err := os.ReadFile(proc(pid, "cmdline"))
	want := coreExe + "\x00"
	if guard {
		want += "--guard\x00"
	}
	if err != nil || string(cmd) != want {
		return process{}, errUnsafe
	}
	after, _, err := identity(pid)
	if err != nil || after != p {
		return process{}, errUnsafe
	}
	if guard {
		l.guardPID = pid
	}
	return p, nil
}
func (l *linuxSystem) alive(p process) (bool, error) {
	if p == (process{}) {
		return false, nil
	}
	current, _, err := identity(p.PID)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || current != p {
		return false, errUnsafe
	}
	return true, nil
}
func (l *linuxSystem) ownsTun(core process, ports [2]uint16) bool {
	if !ownsListeners(core.PID, ports) {
		return false
	}
	dir := proc(core.PID, "fdinfo")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, f := range entries {
		data, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err == nil && bytes.Contains(data, []byte("iff:\t"+tunName+"\n")) {
			p, err := l.child(core.PID, false)
			return err == nil && core == p
		}
	}
	return false
}

type bounded struct{ buf bytes.Buffer }

func (b *bounded) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > 4<<20 {
		return 0, errUnsafe
	}
	return b.buf.Write(p)
}
func (l *linuxSystem) inspect(ctx context.Context) (snapshot, error) {
	if !l.trusted() {
		return snapshot{}, errUnsafe
	}
	rules, foreign, err := policyRules(ctx)
	if err != nil {
		return snapshot{}, errUnsafe
	}
	var slots [8]digest
	for i, r := range rules {
		if r != nil {
			slots[i] = hash(r)
		}
	}
	s, err := inspectTools(func(name string, args ...string) ([]byte, error) {
		if !l.trusted() || l.files[name] == nil {
			return nil, errUnsafe
		}
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Dir = "/"
		cmd.Env = []string{"LC_ALL=C", "PATH=/usr/sbin:/usr/bin", "SYSTEMD_COLORS=0", "SYSTEMD_PAGER=cat"}
		var out bounded
		cmd.Stdout = &out
		if cmd.Run() != nil {
			return nil, errUnsafe
		}
		return out.buf.Bytes(), nil
	}, l.q.Plan, l.guardPID, slots, foreign)
	if err != nil || s.Guard.Handle != 0 && !guardSocket(ctx, l.guardPID, s.Guard.Handle) {
		return snapshot{}, errUnsafe
	}
	// Only the measured systemd-resolved stub layout is supported. Never
	// overwrite a resolver file or try to repair an unrelated link.
	const stub = "/run/systemd/resolve/stub-resolv.conf"
	if !sameFile("/etc/resolv.conf", stub) {
		return snapshot{}, errUnsafe
	}
	conf, err := os.ReadFile(stub)
	if err != nil || len(conf) == 0 {
		return snapshot{}, errUnsafe
	}
	s.Foreign = fingerprint([]digest{s.Foreign, hash(conf)})
	return s, nil
}
func (l *linuxSystem) traffic(ctx context.Context) error {
	return l.q.Witness.prove(ctx, l.q.Plan.IPv6)
}

// ServeLinux handles an accepted connection in a separately installed,
// already privileged service. No listener, installation or elevation here.
func ServeLinux(c *net.UnixConn) {
	defer c.Close()
	q := approved()
	cred, err := peer(c)
	if err != nil || q == nil || cred.Uid == 0 || os.Geteuid() != 0 || !secure(runtimeDir, os.ModeDir) ||
		!sameFile("/proc/self/exe", helperExe) {
		return
	}
	dir, err := os.Open(runtimeDir)
	if err != nil {
		return
	}
	defer dir.Close()
	if unix.Flock(int(dir.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		return
	}
	owner, _, err := identity(int(cred.Pid))
	if err != nil {
		return
	}
	l := &linuxSystem{disk: disk{dir}, q: q, owner: owner, uid: cred.Uid, files: make(map[string]os.FileInfo)}
	for path, want := range map[string]digest{ownerExe: q.Crown, coreExe: q.Core, helperExe: q.Helper, ipTool: q.IP, nftTool: q.NFT, dnsTool: q.Resolver} {
		if !secure(path, 0) {
			return
		}
		f, err := os.Open(path)
		if err != nil {
			return
		}
		fi, err := f.Stat()
		h := sha256.New()
		_, copyErr := io.Copy(h, f)
		f.Close()
		if err != nil || copyErr != nil || !bytes.Equal(h.Sum(nil), want[:]) {
			return
		}
		l.files[path] = fi
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil || len(boot) != 37 {
		return
	}
	ns, err := os.Readlink("/proc/self/ns/net")
	if err != nil || !l.ownerLive() {
		return
	}
	t := transaction{system: l, journal: l.disk, q: q, current: record{Boot: string(boot), Namespace: ns, UID: cred.Uid, Owner: owner}}
	t.serve(c, l.ownerLive)
}

// Match kernel socket inodes against this child's descriptors, not just
// the system-wide socket listing in its network namespace.
func socketInodes(pid int) map[string]bool {
	dir := proc(pid, "fd")
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	m := make(map[string]bool)
	for _, file := range files {
		target, err := os.Readlink(filepath.Join(dir, file.Name()))
		if err == nil && strings.HasPrefix(target, "socket:[") && strings.HasSuffix(target, "]") {
			m[target[8:len(target)-1]] = true
		}
	}
	return m
}

func ownsListeners(pid int, ports [2]uint16) bool {
	sockets := socketInodes(pid)
	if ports[0] == 0 || len(sockets) == 0 {
		return false
	}
	for _, name := range []string{"tcp", "tcp6", "udp", "udp6"} {
		data, err := os.ReadFile(proc(pid, "net/"+name))
		if err != nil {
			return false
		}
		for line := range strings.Lines(string(data)) {
			row := strings.Fields(line)
			if len(row) < 10 || !sockets[row[9]] {
				continue
			}
			if strings.HasPrefix(name, "tcp") && row[3] != "0A" || strings.HasPrefix(name, "udp") && row[3] != "07" {
				continue
			}
			_, port, ok := strings.Cut(row[1], ":")
			n, err := strconv.ParseUint(port, 16, 16)
			if !ok || err != nil {
				return false
			}
			for i, p := range ports {
				if p == uint16(n) {
					ports[i] = 0
				}
			}
		}
	}
	return ports == [2]uint16{}
}
