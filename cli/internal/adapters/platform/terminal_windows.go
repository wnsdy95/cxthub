package platform

import (
	"os"
	"regexp"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

// fileNameInfoClass is FileNameInfo of FILE_INFO_BY_HANDLE_CLASS.
const fileNameInfoClass = 2

// minttyPipe is the name of a pipe mintty gives a program as its terminal.
var minttyPipe = regexp.MustCompile(`^\\(cygwin|msys)-[0-9a-f]{16}-pty[0-9]+-(from|to)-master$`)

func isTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	handle := syscall.Handle(f.Fd())
	var mode uint32
	if syscall.GetConsoleMode(handle, &mode) == nil {
		return true
	}
	if kind, err := syscall.GetFileType(handle); err != nil || kind != syscall.FILE_TYPE_PIPE {
		return false
	}
	return isMinttyPipeName(pipeName(handle))
}

func isMinttyPipeName(name string) bool { return minttyPipe.MatchString(name) }

// pipeName is the name GetFileInformationByHandleEx(FileNameInfo) gives a
// named pipe, such as \msys-1888ae32e00d56aa-pty0-from-master; "" when it
// gives none.
func pipeName(handle syscall.Handle) string {
	// FILE_NAME_INFO: a DWORD length in bytes, then the name in UTF-16.
	var buffer [4 + 2*syscall.MAX_PATH]byte
	r1, _, _ := procGetFileInformationByHandleEx.Call(uintptr(handle), fileNameInfoClass, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)))
	if r1 == 0 {
		return ""
	}
	length := int(*(*uint32)(unsafe.Pointer(&buffer[0])))
	if length <= 0 || length > len(buffer)-4 || length%2 != 0 {
		return ""
	}
	name := make([]uint16, length/2)
	for index := range name {
		name[index] = uint16(buffer[4+2*index]) | uint16(buffer[5+2*index])<<8
	}
	return string(utf16.Decode(name))
}

func rootFolder() string {
	drive := os.Getenv("SystemDrive")
	if len(drive) != 2 || drive[1] != ':' || (drive[0]|0x20) < 'a' || (drive[0]|0x20) > 'z' {
		drive = "C:"
	}
	return drive + `\`
}
