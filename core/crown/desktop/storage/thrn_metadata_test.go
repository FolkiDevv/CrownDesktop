package storage

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

// Replace only the on-wire QString. A marshal through a map would erase
// duplicate keys, escaped spellings, and trailing data before the test.
func thrnWithMetadata(archive []byte, raw string) []byte {
	u := utf16.Encode([]rune(raw))
	end := 12 + int(binary.LittleEndian.Uint32(archive[8:12]))
	var out bytes.Buffer
	out.Write(archive[:8])
	binary.Write(&out, binary.LittleEndian, uint32(2*len(u)))
	binary.Write(&out, binary.LittleEndian, u)
	out.Write(archive[end:])
	return out.Bytes()
}

func TestThrnMetadataQtParts(t *testing.T) {
	// Shared vectors for BackupPartsFromMeta. d and i denote the database
	// and an icon. prsoti stands for profiles, routes, settings, otp,
	// ipLists and icons. "-" has no available parts, "!" is invalid JSON
	// or a non-object. An empty QString is allowed by the Qt reader.
	for _, tc := range []struct {
		name        string
		version     uint32
		raw         string
		files, want string
	}{
		{"v1", 1, `{"parts":{"profiles":false,"otp":true,"ipLists":true}}`, "di", "prsi"},
		{"empty", 2, ``, "di", "prsi"},
		{"absent", 2, `{"Parts":{"otp":true}}`, "d", "prs"},
		{"all", 2, `{"parts":{"profiles":true,"routes":true,"settings":true,"otp":true,"ipLists":true,"icons":true}}`, "di", "prsoti"},
		{"case", 2, `{"parts":{"Profiles":true,"ROUTES":true,"Settings":true,"OTP":true,"iplists":true,"ICONS":true}}`, "di", "-"},
		{"case-after", 2, `{"parts":{"profiles":true,"Profiles":false,"settings":false,"SETTINGS":true,"ipLists":true,"IPLISTS":false}}`, "di", "pt"},
		{"types", 2, `{"parts":{"profiles":1,"routes":"true","settings":null,"otp":[true],"ipLists":{"value":true},"icons": true }}`, "di", "i"},
		{"cancel-null", 2, `{"parts":{"profiles":true,"profiles":null,"routes":true}}`, "d", "r"},
		{"cancel-string", 2, `{"parts":{"settings":true,"settings":"true","otp":true}}`, "d", "o"},
		{"cancel-number", 2, `{"parts":{"ipLists":true,"ipLists":1,"icons":true,"icons":0}}`, "di", "-"},
		{"cancel-false", 2, `{"parts":{"profiles":true,"profiles":false,"icons":true,"icons":false}}`, "di", "-"},
		{"enable-last", 2, `{"parts":{"otp":false,"otp":true,"icons":0,"icons":true}}`, "di", "oi"},
		{"escaped", 2, `{"parts":{"profiles":true,"profi\u006ces":null,"ip\u004cists":true}}`, "d", "t"},
		{"duplicate-parts", 2, `{"parts":{"profiles":true},"parts":{"icons":true}}`, "di", "i"},
		{"last-null", 2, `{"parts":{"profiles":true},"parts":null}`, "di", "-"},
		{"bad-container", 2, `{"parts":[{"profiles":true}]}`, "di", "-"},
		{"no-db", 2, `{"parts":{"profiles":true,"settings":true,"otp":true,"icons":true}}`, "i", "i"},
		{"no-icons", 2, `{"parts":{"icons":true,"routes":true}}`, "d", "r"},
		{"none", 2, `{"parts":{"profiles":true,"icons":true}}`, "", "-"},
		{"spaces", 2, `  {"parts":{"settings": true }}  `, "d", "s"},
		{"trailing", 2, `{"parts":{"settings":true}}{"parts":{}}`, "d", "!"},
		{"junk", 1, `{}x`, "d", "!"},
		{"null", 2, `null`, "di", "!"},
		{"array", 2, `[]`, "di", "!"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string][]byte{"crown.json": []byte("{}")}
			if strings.Contains(tc.files, "d") {
				files["database"] = []byte("database")
			}
			if strings.Contains(tc.files, "i") {
				files["icons/Off.png"] = []byte("icon")
			}
			wire := thrnWithMetadata(qtArchive(tc.version, map[string]any{}, files), tc.raw)
			a, err := ReadArchive(bytes.NewReader(wire))
			switch tc.want {
			case "-", "!":
				want := ErrThrnNothing
				if tc.want == "!" {
					want = ErrThrnDamaged
				}
				if !errors.Is(err, want) || a != nil {
					t.Fatalf("want %v, got %v, archive returned %t", want, err, a != nil)
				}
			default:
				if err != nil {
					t.Fatal(err)
				}
				has := func(code string) bool { return strings.Contains(tc.want, code) }
				want := Parts{Profiles: has("p"), Routes: has("r"), Settings: has("s"), OTP: has("o"), IPLists: has("t"), Icons: has("i")}
				if got := a.Parts(); got != want {
					t.Fatalf("got %+v, want %+v", got, want)
				}
			}
		})
	}
}

func TestThrnMetadataRestoreSelection(t *testing.T) {
	source := makeProfile(t, tempDir(t), "subscriptions")
	db, err := os.ReadFile(filepath.Join(source, "crown.db"))
	if err != nil {
		t.Fatal(err)
	}
	var wire bytes.Buffer
	files := map[string][]byte{"database": db, "icons/Off.png": []byte("selected")}
	if err := WriteArchive(&wire, nil, AllParts, files); err != nil {
		t.Fatal(err)
	}
	// Even a genuine database must not make an unadvertised part available.
	raw := `{"parts":{"Profiles":true,"settings":true,"settings":null,"icons":true,"future":42},"future_meta":{"group":"kept"}}`
	data := thrnWithMetadata(wire.Bytes(), raw)
	a, err := ReadArchive(bytes.NewReader(data))
	if err != nil || a.Parts() != (Parts{Icons: true}) {
		t.Fatalf("unexpected archive selection: %v", err)
	}
	if string(a.Meta["future_meta"]) != `{"group":"kept"}` || !bytes.Contains(a.Meta["parts"], []byte(`"future":42`)) {
		t.Fatal("lost unknown metadata")
	}
	config := makeProfile(t, tempDir(t), "upgrade")
	s, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	before := treeHash(t, config)
	for _, request := range []Parts{{Profiles: true}, {Settings: true, Icons: true}} {
		if err := s.RestoreArchive(data, request, tempDir(t), testSupport()); err == nil || treeHash(t, config) != before {
			t.Fatal("unavailable selection was accepted or changed local data")
		}
	}
	if err := s.RestoreArchive(data, a.Parts(), tempDir(t), testSupport()); err != nil {
		t.Fatal(err)
	}
	icon, err := os.ReadFile(filepath.Join(config, "icons", "Off.png"))
	if err != nil || string(icon) != "selected" || qtRead(t, config, "SELECT COUNT(*) FROM profiles") != "1" {
		t.Fatal("expected only the selected icon to be restored")
	}
}
