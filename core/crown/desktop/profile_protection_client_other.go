//go:build !linux || android

package desktop

func (ProfileSource) clientProtection() *protectionPlatform { return nil }
