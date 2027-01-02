package protectionrecovery

import (
	"context"
	"encoding/binary"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/mdlayher/netlink"
	"golang.org/x/sys/unix"
)

func kernel(ctx context.Context, protocol int) (*netlink.Conn, error) {
	c, err := netlink.Dial(protocol, nil)
	if err != nil {
		return nil, errUnsafe
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(2 * time.Second)
	}
	if c.SetDeadline(deadline) != nil {
		c.Close()
		return nil, errUnsafe
	}
	return c, nil
}

// Preserve every selector, action and attribute, including ones an iproute2
// JSON projection might omit. Slot occupancy alone never authorises deletion.
type ruleSet [8][]byte

func policyRules(ctx context.Context) (ruleSet, digest, error) {
	var rules ruleSet
	var other [][]byte
	c, err := kernel(ctx, unix.NETLINK_ROUTE)
	if err != nil {
		return rules, digest{}, err
	}
	defer c.Close()
	for i, family := range []byte{unix.AF_INET, unix.AF_INET6} {
		req := netlink.Message{Header: netlink.Header{Type: unix.RTM_GETRULE, Flags: netlink.Request | netlink.Dump}, Data: make([]byte, 12)}
		req.Data[0] = family
		msgs, err := c.Execute(req)
		if err != nil || len(msgs) == 0 {
			return rules, digest{}, errUnsafe
		}
		for _, m := range msgs {
			if m.Header.Type != unix.RTM_NEWRULE || m.Header.Flags&netlink.DumpInterrupted != 0 || len(m.Data) < 12 || m.Data[0] != family {
				return rules, digest{}, errUnsafe
			}
			attrs, err := netlink.UnmarshalAttributes(m.Data[12:])
			if err != nil {
				return rules, digest{}, errUnsafe
			}
			var priority, tableID uint32
			for _, a := range attrs {
				switch a.Type {
				case unix.FRA_PRIORITY, unix.FRA_TABLE:
					if len(a.Data) != 4 {
						return rules, digest{}, errUnsafe
					}
					v := binary.NativeEndian.Uint32(a.Data)
					if a.Type == unix.FRA_PRIORITY {
						priority = v
					} else {
						tableID = v
					}
				}
			}
			var slot int
			switch {
			case priority >= 9000 && priority <= 9002:
				slot = int(priority) - 9000
			case priority == 32768:
				slot = 3
			case priority >= 9003 && priority <= 9010 || tableID == 2022:
				return rules, digest{}, errUnsafe
			default:
				other = append(other, m.Data)
				continue
			}
			slot += 4 * i
			if rules[slot] != nil {
				return rules, digest{}, errUnsafe
			}
			rules[slot] = m.Data
		}
	}
	return rules, fingerprint(other), nil
}

const nftTableHandle = 4 // NFTA_TABLE_HANDLE
const nftSubsystem = unix.NFNL_SUBSYS_NFTABLES << 8

func generation(c *netlink.Conn) (uint32, error) {
	msgs, err := c.Execute(netlink.Message{Header: netlink.Header{Type: nftSubsystem | unix.NFT_MSG_GETGEN, Flags: netlink.Request}, Data: make([]byte, 4)})
	if err != nil || len(msgs) != 1 || len(msgs[0].Data) < 4 {
		return 0, errUnsafe
	}
	attrs, err := netlink.UnmarshalAttributes(msgs[0].Data[4:])
	if err != nil {
		return 0, errUnsafe
	}
	for _, a := range attrs {
		if a.Type == unix.NFTA_GEN_ID && len(a.Data) == 4 {
			return binary.BigEndian.Uint32(a.Data), nil
		}
	}
	return 0, errUnsafe
}

// The generation was sampled BEFORE the final full readback. A different
// nft writer between inspection and deletion invalidates the entire batch.
func deleteRedirect(c *netlink.Conn, gen uint32, handle uint64) error {
	if gen == 0 || handle == 0 {
		return errUnsafe
	}
	attr, err := netlink.MarshalAttributes([]netlink.Attribute{{Type: unix.NFNL_BATCH_GENID, Data: binary.BigEndian.AppendUint32(nil, gen)}})
	if err != nil {
		return errUnsafe
	}
	key, err := netlink.MarshalAttributes([]netlink.Attribute{{Type: nftTableHandle, Data: binary.BigEndian.AppendUint64(nil, handle)}})
	if err != nil {
		return errUnsafe
	}
	header := []byte{0, 0, 0, unix.NFNL_SUBSYS_NFTABLES}
	sent, err := c.SendMessages([]netlink.Message{
		{Header: netlink.Header{Type: unix.NFNL_MSG_BATCH_BEGIN, Flags: netlink.Request}, Data: append(header, attr...)},
		{Header: netlink.Header{Type: nftSubsystem | unix.NFT_MSG_DELTABLE, Flags: netlink.Request | netlink.Acknowledge}, Data: append([]byte{unix.NFPROTO_INET, 0, 0, 0}, key...)},
		{Header: netlink.Header{Type: unix.NFNL_MSG_BATCH_END, Flags: netlink.Request}, Data: header},
	})
	if err != nil {
		return errUnsafe
	}
	replies, err := c.Receive()
	if err != nil || len(replies) != 1 || replies[0].Header.Type != netlink.Error || netlink.Validate(sent[1], replies) != nil {
		return errUnsafe
	}
	return nil
}

func (l *linuxSystem) remove(ctx context.Context, before snapshot, slot int) error {
	if slot < 0 || slot > 8 || !l.trusted() {
		return errUnsafe
	}
	if slot == 8 {
		c, err := kernel(ctx, unix.NETLINK_NETFILTER)
		if err != nil {
			return errUnsafe
		}
		defer c.Close()
		gen, err := generation(c)
		if err != nil {
			return errUnsafe
		}
		s, err := l.inspect(ctx)
		if err != nil || s != before || ctx.Err() != nil {
			return errUnsafe
		}
		return deleteRedirect(c, gen, s.Redirect.Handle)
	}
	s, err := l.inspect(ctx)
	if err != nil || s != before || s.Rules[slot] == (digest{}) {
		return errUnsafe
	}
	c, err := kernel(ctx, unix.NETLINK_ROUTE)
	if err != nil {
		return errUnsafe
	}
	defer c.Close()
	rules, _, err := policyRules(ctx)
	if err != nil || rules[slot] == nil || hash(rules[slot]) != s.Rules[slot] || ctx.Err() != nil {
		return errUnsafe
	}
	_, err = c.Execute(netlink.Message{Header: netlink.Header{Type: unix.RTM_DELRULE, Flags: netlink.Request | netlink.Acknowledge}, Data: rules[slot]})
	return err
}

// An owner flag and a process-shaped name alone are insufficient. Match the
// kernel-reported owning netlink port to a socket still held by this guard.
func guardSocket(ctx context.Context, pid int, handle uint64) bool {
	if pid <= 1 || handle == 0 {
		return false
	}
	c, err := kernel(ctx, unix.NETLINK_NETFILTER)
	if err != nil {
		return false
	}
	defer c.Close()
	name := "throne-guard-" + strconv.Itoa(pid)
	query, err := netlink.MarshalAttributes([]netlink.Attribute{{Type: unix.NFTA_TABLE_NAME, Data: []byte(name + "\x00")}})
	if err != nil {
		return false
	}
	reply, err := c.Execute(netlink.Message{Header: netlink.Header{Type: nftSubsystem | unix.NFT_MSG_GETTABLE, Flags: netlink.Request}, Data: append([]byte{unix.NFPROTO_INET, 0, 0, 0}, query...)})
	if err != nil || len(reply) != 1 || len(reply[0].Data) < 4 {
		return false
	}
	attrs, err := netlink.UnmarshalAttributes(reply[0].Data[4:])
	if err != nil {
		return false
	}
	var port uint32
	var owner, match bool
	const nftTableOwner = 7 // NFTA_TABLE_OWNER
	for _, a := range attrs {
		switch a.Type {
		case unix.NFTA_TABLE_FLAGS:
			owner = len(a.Data) == 4 && binary.BigEndian.Uint32(a.Data)&2 != 0
		case nftTableHandle:
			match = len(a.Data) == 8 && binary.BigEndian.Uint64(a.Data) == handle
		case nftTableOwner:
			if len(a.Data) == 4 {
				port = binary.BigEndian.Uint32(a.Data)
			}
		}
	}
	if !owner || !match || port == 0 {
		return false
	}
	sockets := socketInodes(pid)
	data, err := os.ReadFile(proc(pid, "net/netlink"))
	if err != nil {
		return false
	}
	for line := range strings.Lines(string(data)) {
		row := strings.Fields(line)
		if len(row) == 10 && row[1] == strconv.Itoa(unix.NETLINK_NETFILTER) && row[2] == strconv.FormatUint(uint64(port), 10) && sockets[row[9]] {
			return true
		}
	}
	return false
}
