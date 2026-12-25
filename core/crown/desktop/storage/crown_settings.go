package storage

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"unicode/utf8"
)

const crownSettings = "crown.json"

func readCrownSettings(dir string) ([]byte, error) {
	path := filepath.Join(dir, crownSettings)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, ErrLinkEscape
	}
	if info.Size() > MaxArchiveSize {
		return nil, ErrThrnTooLarge
	}
	return os.ReadFile(path)
}

// Unmarshalling straight into a map would silently discard a duplicate
// connection_method and could select a different network mode.
func decodeCrownSettings(data []byte) (map[string]json.RawMessage, error) {
	invalid := errors.New("storage: invalid crown.json")
	if !utf8.Valid(data) || !json.Valid(data) {
		return nil, invalid
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return nil, invalid
	}
	values := make(map[string]json.RawMessage)
	for d.More() {
		t, err := d.Token()
		key, ok := t.(string)
		if err != nil || !ok || values[key] != nil {
			return nil, invalid
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return nil, invalid
		}
		values[key] = value
	}
	return values, nil
}

// As in CrownSettings::forBackup and restoreBackup, the selected connection
// method belongs to the device even if an old archive contains it.
func portableSettings(data []byte) ([]byte, error) {
	values, err := decodeCrownSettings(data)
	if err != nil {
		return nil, err
	}
	delete(values, "connection_method")
	return json.Marshal(values)
}

// Qt stores the preferred connection method separately from its live
// switches in the database. Neither may silently choose a different mode.
func (s Support) settingsBlocker(data []byte, existingDB bool) *Finding {
	var values map[string]json.RawMessage
	var err error
	if data != nil {
		values, err = decodeCrownSettings(data)
	}
	if err != nil {
		return &Finding{Blocker, "crown_settings", "the Crown settings cannot be read"}
	}
	if raw, ok := values["connection_method"]; ok {
		var method string
		if json.Unmarshal(raw, &method) != nil || !(method == "proxy_only" || method == "tun" && s.TUN || method == "proxy" && s.SystemProxy) {
			return &Finding{Blocker, "connection_method", "the saved connection method cannot be reproduced"}
		}
	} else if existingDB && !s.TUN {
		// ConnectionMethod::Current chooses TUN for an unset preference.
		return &Finding{Blocker, "connection_method", "the default TUN connection method cannot be reproduced"}
	}
	if raw, ok := values["traffic_mode"]; ok {
		var mode string
		if json.Unmarshal(raw, &mode) != nil || mode != "custom" && (!s.Routes || mode != "auto" && mode != "smart" && mode != "whitelist") {
			return &Finding{Blocker, "traffic_mode", "the saved traffic mode cannot be reproduced"}
		}
	}
	return nil
}
