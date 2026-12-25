package connection

import (
	"errors"
	"strconv"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const internetSettingsPath = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`

type registryInternetSettings struct{}

func (registryInternetSettings) Get(name string) (string, bool, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, internetSettingsPath, registry.QUERY_VALUE)
	if err != nil {
		return "", false, err
	}
	defer key.Close()
	if name == "ProxyEnable" {
		v, _, err := key.GetIntegerValue(name)
		if errors.Is(err, registry.ErrNotExist) {
			return "", false, nil
		}
		return dwordText(v), err == nil, err
	}
	v, _, err := key.GetStringValue(name)
	if errors.Is(err, registry.ErrNotExist) {
		return "", false, nil
	}
	return v, err == nil, err
}

func (registryInternetSettings) Set(name, value string) error {
	key, err := registry.OpenKey(registry.CURRENT_USER, internetSettingsPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	if name == "ProxyEnable" {
		v, err := strconv.ParseUint(value, 10, 32)
		if err != nil {
			return err
		}
		return key.SetDWordValue(name, uint32(v))
	}
	return key.SetStringValue(name, value)
}

func (registryInternetSettings) Delete(name string) error {
	key, err := registry.OpenKey(registry.CURRENT_USER, internetSettingsPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	if err := key.DeleteValue(name); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

var procInternetSetOption = windows.NewLazySystemDLL("wininet.dll").NewProc("InternetSetOptionW")

func (registryInternetSettings) Notify() error {
	const settingsChanged, refresh, proxyChanged = 39, 37, 95
	for _, option := range []uintptr{settingsChanged, proxyChanged, refresh} {
		if err := procInternetSetOption.Find(); err != nil {
			return err
		}
		_, _, _ = procInternetSetOption.Call(0, option, 0, 0)
	}
	return nil
}

// DefaultProxyBackend is the system proxy of this OS.
func DefaultProxyBackend(Runner) ProxyBackend {
	return &WindowsProxy{Settings: registryInternetSettings{}}
}
