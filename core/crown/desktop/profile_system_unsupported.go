//go:build (!windows && !linux && !darwin) || ios

package desktop

func platformDeviceFacts() (deviceFacts, error) { return deviceFacts{}, errProfileData }
