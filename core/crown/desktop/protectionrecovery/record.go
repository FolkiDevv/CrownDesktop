package protectionrecovery

import (
	"bytes"
	jsonv2 "encoding/json/v2"
)

// Root ownership is the trust boundary. The leading checksum detects
// damage even when the changed bytes still form a valid process identity.
func encodeRecord(r record) ([]byte, error) {
	body, err := jsonv2.Marshal(r)
	if err != nil {
		return nil, errUnsafe
	}
	sum := hash(body)
	return append(sum[:], body...), nil
}

func decodeRecord(raw []byte) (*record, error) {
	var r record
	if len(raw) <= len(digest{}) || jsonv2.Unmarshal(raw[len(digest{}):], &r, jsonv2.RejectUnknownMembers(true)) != nil {
		return nil, errUnsafe
	}
	canonical, err := encodeRecord(r)
	if err != nil || !bytes.Equal(raw, canonical) {
		return nil, errUnsafe
	}
	return &r, nil
}
