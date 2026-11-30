package platform

import (
	"encoding/binary"
	"os"
	"syscall"
	"unsafe"
)

// fileIDInfoClass is FileIdInfo of FILE_INFO_BY_HANDLE_CLASS.
const fileIDInfoClass = 18

// fileIDInfo is FILE_ID_INFO: a ULONGLONG and a FILE_ID_128, 24 bytes.
type fileIDInfo struct {
	VolumeSerialNumber uint64
	FileID             [16]byte
}

// fileID is GetFileInformationByHandleEx(FileIdInfo): the 64-bit volume
// serial number and the 128-bit file ID, which ReFS and Dev Drive need, as
// their file IDs do not fit the 64 bits of the older call. A file system
// that does not answer it (FAT, some network file systems) gets
// GetFileInformationByHandle, with a 32-bit volume serial number and a 64-bit
// index. Which call answers depends on the file system, so two identities of
// one file come from the same call; were they ever to come from both, the
// file would look replaced, which is the side to err on. FILE_ID_128 holds
// the ID little-endian: on NTFS its low 8 bytes are the file's 64-bit index
// and its high 8 bytes zero.
func fileID(f *os.File) (FileIdentity, error) {
	h := syscall.Handle(f.Fd())
	var info fileIDInfo
	r1, _, _ := procGetFileInformationByHandleEx.Call(uintptr(h), fileIDInfoClass, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info))
	if r1 != 0 {
		return FileIdentity{Volume: info.VolumeSerialNumber,
			Index: [2]uint64{binary.LittleEndian.Uint64(info.FileID[8:]), binary.LittleEndian.Uint64(info.FileID[:8])}}, nil
	}
	var d syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(h, &d); err != nil {
		return FileIdentity{}, &os.PathError{Op: "GetFileInformationByHandle", Path: f.Name(), Err: err}
	}
	return FileIdentity{Volume: uint64(d.VolumeSerialNumber), Index: [2]uint64{0, uint64(d.FileIndexHigh)<<32 | uint64(d.FileIndexLow)}}, nil
}
