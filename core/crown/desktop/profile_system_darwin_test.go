//go:build darwin && !ios

package desktop

import (
	"errors"
	"strings"
	"testing"
)

const syntheticMacUUID = "01AbCdEf-9876-45Aa-BcDe-0123456789Ab"

// Bind only Go fakes, including for opening and closing each library.
// No test calls platformDeviceFacts or consults the machine's registry.
func syntheticMacFacts(t *testing.T, fail string) (deviceFacts, error, string) {
	t.Helper()
	const (
		cf         uintptr = 1
		kit        uintptr = 2
		dictionary uintptr = 3
		entry      uint32  = 4
		key        uintptr = 5
		value      uintptr = 6
		stringType uint64  = 7
	)
	var released string
	failure := errors.New("synthetic private diagnostic")
	open := func(path string, flags int) (uintptr, error) {
		if flags != 0x2|0x4 {
			t.Fatal("unexpected loader flags")
		}
		switch path {
		case "/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation":
			if fail == "foundation" {
				return 0, failure
			}
			return cf, nil
		case "/System/Library/Frameworks/IOKit.framework/IOKit":
			if fail == "kit" {
				return 0, nil
			}
			return kit, nil
		}
		t.Fatal("unexpected library")
		return 0, failure
	}
	closeLib := func(lib uintptr) error {
		switch lib {
		case kit:
			released += "I"
		case cf:
			released += "F"
		default:
			t.Fatal("unknown library closed")
		}
		if fail == "close" && lib == kit {
			return failure
		}
		return nil
	}
	bind := func(lib uintptr, name string, out any) bool {
		if strings.HasPrefix(name, "IO") && lib != kit || strings.HasPrefix(name, "CF") && lib != cf {
			t.Fatal("wrong framework")
		}
		if fail == name {
			return false
		}
		switch name {
		case "IOServiceMatching":
			*out.(*func(string) uintptr) = func(class string) uintptr {
				if class != "IOPlatformExpertDevice" {
					t.Fatal("unexpected class")
				}
				if fail == "match" {
					return 0
				}
				return dictionary
			}
		case "IOServiceGetMatchingService":
			*out.(*func(uint32, uintptr) uint32) = func(port uint32, d uintptr) uint32 {
				if port != 0 || d != dictionary {
					t.Fatal("unexpected service match")
				}
				if fail == "service" {
					return 0
				}
				return entry
			}
		case "IOObjectRelease":
			*out.(*func(uint32) int32) = func(e uint32) int32 {
				if e != entry {
					t.Fatal("wrong service released")
				}
				released += "S"
				if fail == "release" {
					return -1
				}
				return 0
			}
		case "CFStringCreateWithCString":
			*out.(*func(uintptr, string, uint32) uintptr) = func(allocator uintptr, s string, encoding uint32) uintptr {
				if allocator != 0 || s != "IOPlatformUUID" || encoding != 0 {
					t.Fatal("unexpected key")
				}
				if fail == "key" {
					return 0
				}
				return key
			}
		case "IORegistryEntryCreateCFProperty":
			*out.(*func(uint32, uintptr, uintptr, uint32) uintptr) = func(e uint32, k, allocator uintptr, options uint32) uintptr {
				if e != entry || k != key || allocator != 0 || options != 0 {
					t.Fatal("unexpected registry property")
				}
				if fail == "property" {
					return 0
				}
				return value
			}
		case "CFRelease":
			*out.(*func(uintptr)) = func(ref uintptr) {
				switch ref {
				case key:
					released += "K"
				case value:
					released += "V"
				default:
					t.Fatal("released unowned reference")
				}
			}
		case "CFStringGetTypeID":
			*out.(*func() uint64) = func() uint64 {
				if fail == "invalid type" {
					return 0
				}
				return stringType
			}
		case "CFGetTypeID":
			*out.(*func(uintptr) uint64) = func(ref uintptr) uint64 {
				if ref != value {
					t.Fatal("unexpected type query")
				}
				if fail == "wrong type" {
					return stringType + 1
				}
				return stringType
			}
		case "CFStringGetLength":
			*out.(*func(uintptr) int64) = func(ref uintptr) int64 {
				if ref != value || fail == "wrong type" || fail == "invalid type" {
					t.Fatal("measured non-string")
				}
				if fail == "oversize" {
					return 37
				}
				if fail == "short" {
					return 35
				}
				return 36
			}
		case "CFStringGetCString":
			*out.(*func(uintptr, *[37]byte, int64, uint32) uint8) = func(ref uintptr, b *[37]byte, size int64, enc uint32) uint8 {
				if ref != value || size != 37 || enc != 0 || fail == "oversize" || fail == "short" {
					t.Fatal("unbounded conversion")
				}
				copy(b[:], syntheticMacUUID)
				if fail != "unterminated" {
					b[36] = 0
				}
				switch fail {
				case "conversion":
					return 0
				case "nul":
					b[12] = 0
				case "control":
					b[20] = '\n'
				case "nonhex":
					b[5] = 'z'
				case "punctuation":
					b[8] = '0'
				}
				return 1
			}
		default:
			t.Fatal("unexpected symbol")
		}
		return true
	}
	facts, err := macDeviceFacts(open, closeLib, bind)
	return facts, err, released
}

func TestSystemMacIdentity(t *testing.T) {
	facts, err, released := syntheticMacFacts(t, "")
	if err != nil || facts != (deviceFacts{platform: "darwin", uniqueID: syntheticMacUUID}) || facts.hardwareID() != syntheticMacUUID || released != "VKSIF" {
		t.Fatal("lost spelling, collected additional facts or leaked references")
	}
}

func TestSystemMacRefusal(t *testing.T) {
	for _, tc := range []struct {
		releases string
		failures []string
	}{
		{"", []string{"foundation"}},
		{"F", []string{"kit"}},
		{"IF", []string{"match", "service", "IOServiceMatching", "IOServiceGetMatchingService", "IORegistryEntryCreateCFProperty", "IOObjectRelease", "CFStringCreateWithCString", "CFRelease", "CFGetTypeID", "CFStringGetTypeID", "CFStringGetLength", "CFStringGetCString"}},
		{"SIF", []string{"key"}},
		{"KSIF", []string{"property"}},
		{"VKSIF", []string{"invalid type", "wrong type", "oversize", "short", "conversion", "unterminated", "nul", "control", "nonhex", "punctuation", "release", "close"}},
	} {
		for _, failure := range tc.failures {
			t.Run(failure, func(t *testing.T) {
				facts, err, released := syntheticMacFacts(t, failure)
				if err != errProfileData || facts != (deviceFacts{}) || released != tc.releases {
					t.Fatal("partial result, diagnostic or leaked reference")
				}
			})
		}
	}
}
