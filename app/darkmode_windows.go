package app

import (
	"syscall"
	"unsafe"
)

func systemDark() (dark, known bool) {
	path, _ := syscall.UTF16PtrFromString(`Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`)
	name, _ := syscall.UTF16PtrFromString("AppsUseLightTheme")
	var key syscall.Handle
	if syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, path, 0, syscall.KEY_QUERY_VALUE, &key) != nil {
		return false, false
	}
	defer syscall.RegCloseKey(key)
	var kind, light uint32
	n := uint32(4)
	if syscall.RegQueryValueEx(key, name, nil, &kind, (*byte)(unsafe.Pointer(&light)), &n) != nil || kind != syscall.REG_DWORD {
		return false, false
	}
	return light == 0, true
}
