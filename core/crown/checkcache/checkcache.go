// Package checkcache keeps the core's CheckConfig verdicts, so a reconnect checks again only the auto-selector members
// that are new or changed: the desktop client checks every member on every config build, and a big subscription has
// hundreds of them.
//
// The key is the check's kind and the exact text the core is given, so every field of the built member and every
// global setting the client puts in the check (the log level) is in it. In memory only: a new core starts cold, and a
// cold cache only means the core checks everything again.
//
// The behavior follows MemberVerdictCache.kt of FolkiDevv/Crown (ADR 0003).
package checkcache

import (
	"container/list"
	"crypto/sha256"
	"encoding/json"
	"strings"
	"sync"
)

const (
	// Capacity holds several thousand members: the pool cap of an auto-selector is 3000.
	Capacity = 4096

	// KindSingBox is a check of a sing-box config.
	KindSingBox = "singbox"
	// KindXray is a check of an Xray config.
	KindXray = "xray"
)

// Key is the SHA-256 of the kind, a zero byte and the config: a key of fixed size, whatever the size of the config.
type Key [sha256.Size]byte

// KeyOf returns the key of config of kind.
func KeyOf(kind, config string) Key {
	digest := sha256.New()
	digest.Write([]byte(kind))
	digest.Write([]byte{0})
	digest.Write([]byte(config))
	var key Key
	digest.Sum(key[:0])
	return key
}

// Cache is an LRU of verdicts. Safe for concurrent use.
type Cache struct {
	capacity int

	access sync.Mutex
	// order runs from the most to the least recently used entry.
	order    *list.List
	verdicts map[Key]*list.Element
}

type entry struct {
	key     Key
	verdict string
}

// New returns an empty cache that keeps at most capacity verdicts.
func New(capacity int) *Cache {
	return &Cache{capacity: max(capacity, 1), order: list.New(), verdicts: make(map[Key]*list.Element)}
}

// Default is the cache of the core process.
var Default = New(Capacity)

// Verdict returns the verdict on config of kind ("" = the core accepted it, else the core's message), taken from the
// cache or from check, whose answer is then kept. A config that may read anything but its own text is always checked
// (Cacheable). A panic in check propagates and is not kept. Two goroutines missing the same key both run check.
func (c *Cache) Verdict(kind, config string, check func() string) string {
	if !Cacheable(kind, config) {
		return check()
	}
	key := KeyOf(kind, config)
	if verdict, ok := c.get(key); ok {
		return verdict
	}
	verdict := check()
	c.put(key, verdict)
	return verdict
}

// Cached returns the kept verdict on config of kind; ok is false when the core has to be asked.
func (c *Cache) Cached(kind, config string) (verdict string, ok bool) {
	if !Cacheable(kind, config) {
		return "", false
	}
	return c.get(KeyOf(kind, config))
}

// Len returns the number of kept verdicts.
func (c *Cache) Len() int {
	c.access.Lock()
	defer c.access.Unlock()
	return c.order.Len()
}

func (c *Cache) get(key Key) (string, bool) {
	c.access.Lock()
	defer c.access.Unlock()
	element, ok := c.verdicts[key]
	if !ok {
		return "", false
	}
	c.order.MoveToFront(element)
	return element.Value.(*entry).verdict, true
}

func (c *Cache) put(key Key, verdict string) {
	c.access.Lock()
	defer c.access.Unlock()
	if element, ok := c.verdicts[key]; ok {
		element.Value.(*entry).verdict = verdict
		c.order.MoveToFront(element)
		return
	}
	c.verdicts[key] = c.order.PushFront(&entry{key: key, verdict: verdict})
	for c.order.Len() > c.capacity {
		oldest := c.order.Back()
		c.order.Remove(oldest)
		delete(c.verdicts, oldest.Value.(*entry).key)
	}
}

// Cacheable reports whether a verdict on config of kind may be kept: the check reads nothing but the text, so the same
// text gets the same verdict.
//
//   - No string under a key ending in "_path" (sing-box TLS certificate, client key, ECH config) or "file" (Xray
//     certificateFile, keyFile), in any case, but not "profile": the core opens that file when it checks the config,
//     and the file can change under the same text.
//   - No "cert=" anywhere: a Shadowsocks member with v2ray-plugin names its certificate file in plugin_opts.
//   - Only the sections a member check has at the top level: "outbounds" and "log" for Xray, plus "endpoints" for
//     sing-box. Anything else is a full config, whose routing reads geo files and local rule sets.
func Cacheable(kind, config string) bool {
	if namesFile(config) || containsFold(config, "cert=") {
		return false
	}
	var top map[string]json.RawMessage
	if json.Unmarshal([]byte(config), &top) != nil || top == nil {
		return false
	}
	for name := range top {
		switch {
		case strings.EqualFold(name, "outbounds"), strings.EqualFold(name, "log"):
		case kind == KindSingBox && strings.EqualFold(name, "endpoints"):
		default:
			return false
		}
	}
	return true
}

// namesFile reports whether config has a string under a key ending in "_path" or "file" but not "profile", in any
// case. It looks for the end of such a key followed by a colon and the start of a string, with optional JSON
// whitespace in between.
func namesFile(config string) bool {
	for i := 0; i < len(config); i++ {
		if config[i] != '"' || !startsString(config, i+1) {
			continue
		}
		key := config[:i]
		if hasSuffixFold(key, "_path") || hasSuffixFold(key, "file") && !hasSuffixFold(key, "profile") {
			return true
		}
	}
	return false
}

// startsString reports whether config from i is a colon and then a quote, with optional JSON whitespace around the
// colon.
func startsString(config string, i int) bool {
	i = skipSpace(config, i)
	if i >= len(config) || config[i] != ':' {
		return false
	}
	i = skipSpace(config, i+1)
	return i < len(config) && config[i] == '"'
}

func skipSpace(config string, i int) int {
	for i < len(config) && (config[i] == ' ' || config[i] == '\t' || config[i] == '\n' || config[i] == '\r') {
		i++
	}
	return i
}

func containsFold(s, substr string) bool {
	for i := 0; i+len(substr) <= len(s); i++ {
		if strings.EqualFold(s[i:i+len(substr)], substr) {
			return true
		}
	}
	return false
}

func hasSuffixFold(s, suffix string) bool {
	return len(s) >= len(suffix) && strings.EqualFold(s[len(s)-len(suffix):], suffix)
}
