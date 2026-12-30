//go:build !windows

package winapi

func platformBackend() Backend { return NewFake() }
