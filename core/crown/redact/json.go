package redact

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
)

// object is a JSON object that keeps the order of its keys, as org.json on Android does (a LinkedHashMap): a key put
// again keeps its place, a new one goes to the end.
type object struct {
	keys   []string
	values map[string]any
}

func newObject() *object { return &object{values: map[string]any{}} }

func (o *object) has(key string) bool { _, ok := o.values[key]; return ok }

func (o *object) get(key string) any { return o.values[key] }

func (o *object) put(key string, value any) {
	if !o.has(key) {
		o.keys = append(o.keys, key)
	}
	o.values[key] = value
}

func (o *object) remove(key string) {
	if !o.has(key) {
		return
	}
	delete(o.values, key)
	for i, k := range o.keys {
		if k == key {
			o.keys = append(o.keys[:i:i], o.keys[i+1:]...)
			break
		}
	}
}

// The values of a parsed document: *object, []any, string, json.Number, bool or nil.

// parseJSON parses the first JSON value of text; what follows it is ignored, as org.json's JSONObject(String) does.
func parseJSON(text string) (any, error) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	return readValue(dec)
}

func readValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return tok, nil
	}
	switch delim {
	case '{':
		obj := newObject()
		for dec.More() {
			keyTok, err := dec.Token()
			if err != nil {
				return nil, err
			}
			value, err := readValue(dec)
			if err != nil {
				return nil, err
			}
			obj.put(keyTok.(string), value)
		}
		if _, err := dec.Token(); err != nil {
			return nil, err
		}
		return obj, nil
	default: // '['
		list := []any{}
		for dec.More() {
			value, err := readValue(dec)
			if err != nil {
				return nil, err
			}
			list = append(list, value)
		}
		if _, err := dec.Token(); err != nil {
			return nil, err
		}
		return list, nil
	}
}

// parseObject parses text as a JSON object, nil if it is none.
func parseObject(text string) *object {
	v, err := parseJSON(text)
	if err != nil {
		return nil
	}
	obj, _ := v.(*object)
	return obj
}

// writeJSON writes v indented by two spaces per level, without escaping "/", "<", ">" and "&".
func writeJSON(b *bytes.Buffer, v any, level int) {
	newline := func(level int) {
		b.WriteByte('\n')
		for i := 0; i < level; i++ {
			b.WriteString("  ")
		}
	}
	switch v := v.(type) {
	case *object:
		if len(v.keys) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteByte('{')
		for i, k := range v.keys {
			if i > 0 {
				b.WriteByte(',')
			}
			newline(level + 1)
			writeString(b, k)
			b.WriteString(": ")
			writeJSON(b, v.values[k], level+1)
		}
		newline(level)
		b.WriteByte('}')
	case []any:
		if len(v) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteByte('[')
		for i, e := range v {
			if i > 0 {
				b.WriteByte(',')
			}
			newline(level + 1)
			writeJSON(b, e, level+1)
		}
		newline(level)
		b.WriteByte(']')
	case string:
		writeString(b, v)
	case json.Number:
		b.WriteString(v.String())
	case bool:
		if v {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	default:
		b.WriteString("null")
	}
}

func writeString(b *bytes.Buffer, s string) {
	enc := json.NewEncoder(b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	b.Truncate(b.Len() - 1) // the newline Encode adds
}

// RedactJSON cleans a JSON document (the final configuration, report.json) and returns it as valid indented JSON: in
// the parsed tree the values under every key the line patterns would clean become the string "<redacted>", then every
// other string — values and keys — goes through Redact on its own, and the tree is written out. The patterns never see
// the JSON syntax around a string, so they cannot take a closing quote or cut an array. Not a JSON object: RedactText.
func (r *Redactor) RedactJSON(text string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	tree := parseObject(text)
	if tree == nil {
		return eachLine(text, r.redact)
	}
	r.redactTree(tree)
	var b bytes.Buffer
	writeJSON(&b, tree, 0)
	return b.String()
}

func (r *Redactor) redactTree(node *object) {
	for _, key := range append([]string(nil), node.keys...) {
		var cleaned any = "<redacted>"
		if !IsSecretKey(key) {
			cleaned = r.redactValue(node.get(key))
		}
		// A key may name a host (DNS "hosts", a rule keyed by domain): it is cleaned like a value; two keys that clean
		// to the same label keep both values.
		newKey := r.redact(key)
		if newKey == key {
			node.put(key, cleaned)
			continue
		}
		node.remove(key)
		unique := newKey
		for n := 2; node.has(unique); n++ {
			unique = newKey + "#" + strconv.Itoa(n)
		}
		node.put(unique, cleaned)
	}
}

func (r *Redactor) redactValue(value any) any {
	switch v := value.(type) {
	case string:
		return r.redact(v)
	case json.Number:
		// A number that is a known secret value whole (a numeric password, a server's port given as a secret).
		if r.isWholeSecret(v.String()) {
			return "<redacted>"
		}
		return v
	case *object:
		r.redactTree(v)
		return v
	case []any:
		for i := range v {
			v[i] = r.redactValue(v[i])
		}
		return v
	}
	return value
}

// isWholeSecret tells whether text is one of the known secret values, whole.
func (r *Redactor) isWholeSecret(text string) bool {
	f := fold(text)
	for _, g := range r.secrets {
		if len(f.runes) > 0 {
			for _, lit := range g.byFirst[f.lower[0]] {
				if len(lit) == len(f.lower) && f.hasAt(0, lit) {
					return true
				}
			}
		}
	}
	return false
}
