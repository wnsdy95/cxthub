package platform

import (
	"os"
	"syscall"
	"unsafe"
)

const (
	seFileObject              = 1 // SE_FILE_OBJECT of SE_OBJECT_TYPE
	ownerSecurityInformation  = 1 // OWNER_SECURITY_INFORMATION
	tokenElevationInformation = syscall.TokenElevation
)

// isOwner reads the owner SID of the file with GetSecurityInfo and compares
// it with the user SID of this process's token. GetSecurityInfo needs
// READ_CONTROL on the handle, which GENERIC_READ and GENERIC_WRITE include
// (STANDARD_RIGHTS_READ and STANDARD_RIGHTS_WRITE are READ_CONTROL), so every
// handle os.OpenFile opens has it. Unlike most calls it returns its error
// code instead of setting the last error, and the owner SID points into the
// security descriptor it allocates, which LocalFree releases once the SIDs
// are compared. SIDs are compared in their string form, S-1-5-..., which
// names one SID.
func isOwner(f *os.File) (bool, error) {
	var owner *syscall.SID
	var descriptor uintptr
	r0, _, _ := procGetSecurityInfo.Call(f.Fd(), seFileObject, ownerSecurityInformation,
		uintptr(unsafe.Pointer(&owner)), 0, 0, 0, uintptr(unsafe.Pointer(&descriptor)))
	if r0 != 0 {
		return false, &os.PathError{Op: "GetSecurityInfo", Path: f.Name(), Err: syscall.Errno(r0)}
	}
	defer syscall.LocalFree(syscall.Handle(descriptor))
	if owner == nil {
		return false, &os.PathError{Op: "GetSecurityInfo", Path: f.Name(), Err: syscall.ERROR_NOT_FOUND}
	}
	fileOwner, err := owner.String()
	if err != nil {
		return false, err
	}
	user, err := tokenUser()
	if err != nil {
		return false, err
	}
	return fileOwner == user, nil
}

// tokenUser is the user SID of this process's token, as a string.
func tokenUser() (string, error) {
	token, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return "", err
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return "", err
	}
	return user.User.Sid.String()
}

// isElevated is GetTokenInformation(TokenElevation) of this process's token:
// TOKEN_ELEVATION is one DWORD, TokenIsElevated, nonzero when the token has
// an administrator's rights.
func isElevated() (bool, error) {
	token, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return false, err
	}
	defer token.Close()
	var elevated, size uint32
	if err := syscall.GetTokenInformation(token, tokenElevationInformation, (*byte)(unsafe.Pointer(&elevated)), uint32(unsafe.Sizeof(elevated)), &size); err != nil {
		return false, err
	}
	return elevated != 0, nil
}
