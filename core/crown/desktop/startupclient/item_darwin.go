package startupclient

// The ad-hoc Simple test bundle has no signed login helper or launch
// context to distinguish a login from an explicit Dock launch. Do not
// hide normal launches or edit the Qt bundle's login item.
func Installed() Item { return nil }
