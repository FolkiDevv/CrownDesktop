package remote

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strconv"
	"unicode/utf8"
)

// The parsed payload keeps what the strict check needs and encoding/json's maps lose: a key that is present with
// null, the text of a number (1 and 1.0 are different), and a duplicate key. The parse is strict RFC 8259 JSON on
// purpose: Android's org.json on the phone is lenient (the last of duplicate keys wins; comments, single quotes, -0
// as 0); the JVM tests of Crown refuse duplicates as here. The backend writes compact standard JSON and signs it, so
// a change the phone takes and the desktop refuses (invalid_value) needs a backend that breaks its own format.

// object is a JSON object; keys keeps the order of the payload.
type object struct {
	keys   []string
	values map[string]any
}

func (o *object) has(key string) bool {
	_, ok := o.values[key]
	return ok
}

func (o *object) get(key string) any { return o.values[key] }

// null is a JSON null (a key present with null, unlike a missing key).
type null struct{}

var errJSON = errors.New("remote: bad json")

const maxDepth = 32

// parseObject reads data as strict UTF-8 holding one JSON object and nothing after it.
func parseObject(data []byte) (*object, bool) {
	if !utf8.Valid(data) {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	value, err := readValue(dec, 0)
	if err != nil {
		return nil, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, false
	}
	o, ok := value.(*object)
	return o, ok
}

func readValue(dec *json.Decoder, depth int) (any, error) {
	if depth > maxDepth {
		return nil, errJSON
	}
	token, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := token.(type) {
	case json.Delim:
		switch t {
		case '{':
			o := &object{values: map[string]any{}}
			for dec.More() {
				keyToken, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, ok := keyToken.(string)
				if !ok {
					return nil, errJSON
				}
				if o.has(key) {
					return nil, errJSON
				}
				value, err := readValue(dec, depth+1)
				if err != nil {
					return nil, err
				}
				o.keys = append(o.keys, key)
				o.values[key] = value
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return o, nil
		case '[':
			list := []any{}
			for dec.More() {
				value, err := readValue(dec, depth+1)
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
		return nil, errJSON
	case nil:
		return null{}, nil
	default:
		// string, bool, json.Number
		return t, nil
	}
}

var integerText = regexp.MustCompile(`^-?(0|[1-9][0-9]*)$`)

// integer is a JSON integer (not 1.0, not 1e3, not "1", not beyond int64).
func integer(value any) (int64, bool) {
	number, ok := value.(json.Number)
	if !ok {
		return 0, false
	}
	text := string(number)
	if !integerText.MatchString(text) || text == "-0" {
		return 0, false
	}
	n, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}
