package selfupdate

import (
	"errors"
	"syscall"
	"unsafe"
)

// The key and value of domain.SystemPolicyValue.
const (
	policyKey   = `SOFTWARE\Policies\cxt`
	policyValue = "AutoUpdate"
	regDWORD    = 4 // REG_DWORD
	// keyWow6464Key is KEY_WOW64_64KEY: the 64-bit view of the registry,
	// also for a program that runs under emulation, so that every cxt of
	// the computer reads the one value an administrator set.
	keyWow6464Key = 0x0100
)

// readSystemPolicy reads HKLM\SOFTWARE\Policies\cxt\AutoUpdate. found is
// false when the key or the value does not exist; a value that is not a
// DWORD is found, with errPolicyNotDWORD.
func readSystemPolicy() (value uint32, found bool, err error) {
	name, err := syscall.UTF16PtrFromString(policyKey)
	if err != nil {
		return 0, false, err
	}
	var key syscall.Handle
	if err := syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, name, 0, syscall.KEY_QUERY_VALUE|keyWow6464Key, &key); err != nil {
		if errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) || errors.Is(err, syscall.ERROR_PATH_NOT_FOUND) {
			return 0, false, nil
		}
		return 0, true, err
	}
	defer syscall.RegCloseKey(key)
	valueName, err := syscall.UTF16PtrFromString(policyValue)
	if err != nil {
		return 0, false, err
	}
	var kind, size uint32 = 0, 4
	err = syscall.RegQueryValueEx(key, valueName, nil, &kind, (*byte)(unsafe.Pointer(&value)), &size)
	switch {
	case errors.Is(err, syscall.ERROR_FILE_NOT_FOUND):
		return 0, false, nil
	case errors.Is(err, syscall.ERROR_MORE_DATA):
		return 0, true, errPolicyNotDWORD
	case err != nil:
		return 0, true, err
	case kind != regDWORD || size != 4:
		return 0, true, errPolicyNotDWORD
	}
	return value, true, nil
}
