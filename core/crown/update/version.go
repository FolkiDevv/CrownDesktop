package update

import (
	"fmt"
	"regexp"
	"strconv"
)

// Version is a Crown version as docs/agents/release.md publishes it: MAJOR.MINOR.PATCH for a stable release,
// MAJOR.MINOR.PATCH-pre.N for a preview (N >= 1). A preview comes before the stable release of the same numbers.
type Version struct {
	Major, Minor, Patch int
	// Pre is N of -pre.N; 0 for a stable release.
	Pre int
}

// versionPattern takes nothing else: no other suffix, no leading zeros, no build metadata. A tag that does not match
// is not a Crown release (the rolling "preview" pre-release, a hand-made tag) and is never offered.
var versionPattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})(?:-pre\.([1-9][0-9]{0,8}))?$`)

// ParseVersion reads "1.0.0" or "1.0.0-pre.3", as NKR_VERSION has it.
func ParseVersion(text string) (Version, error) {
	match := versionPattern.FindStringSubmatch(text)
	if match == nil {
		return Version{}, fmt.Errorf("%q is not a Crown version", text)
	}
	var v Version
	// The pattern bounds every number to nine digits, so Atoi cannot fail or overflow.
	v.Major, _ = strconv.Atoi(match[1])
	v.Minor, _ = strconv.Atoi(match[2])
	v.Patch, _ = strconv.Atoi(match[3])
	if match[4] != "" {
		v.Pre, _ = strconv.Atoi(match[4])
	}
	return v, nil
}

// ParseTag reads a release tag: "v" and a version (v1.0.0, v1.0.0-pre.3).
func ParseTag(tag string) (Version, error) {
	if len(tag) < 2 || tag[0] != 'v' {
		return Version{}, fmt.Errorf("%q is not a Crown release tag", tag)
	}
	return ParseVersion(tag[1:])
}

// Stable is whether v is a stable release rather than a preview.
func (v Version) Stable() bool { return v.Pre == 0 }

// Compare is -1, 0 or 1 as v is older than, the same as or newer than o.
func (v Version) Compare(o Version) int {
	for _, d := range [...]int{v.Major - o.Major, v.Minor - o.Minor, v.Patch - o.Patch} {
		switch {
		case d < 0:
			return -1
		case d > 0:
			return 1
		}
	}
	switch {
	case v.Pre == o.Pre:
		return 0
	case v.Pre == 0: // the stable release comes after all its previews
		return 1
	case o.Pre == 0:
		return -1
	case v.Pre < o.Pre:
		return -1
	default:
		return 1
	}
}

func (v Version) String() string {
	if v.Stable() {
		return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
	}
	return fmt.Sprintf("%d.%d.%d-pre.%d", v.Major, v.Minor, v.Patch, v.Pre)
}

// Tag is the release tag of v.
func (v Version) Tag() string { return "v" + v.String() }
