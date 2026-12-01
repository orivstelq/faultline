//go:build windows && amd64

package localfile

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

const (
	objCaseInsensitive  = 0x40
	objDontReparse      = 0x1000
	fileDirectory       = 0x000001
	fileNonDirectory    = 0x000040
	fileSynchronous     = 0x000020
	fileCompleteOplock  = 0x000100
	fileOpenReparse     = 0x200000
	fileOpenExisting    = 1 // NT FILE_OPEN
	fileTraverse        = 0x20
	fileReadAttributes  = 0x80
	fileAttributeDevice = 0x40
)

var (
	queryDOSDevice = syscall.NewLazyDLL("kernel32.dll").NewProc("QueryDosDeviceW")
	ntCreateFile   = syscall.NewLazyDLL("ntdll.dll").NewProc("NtCreateFile")
)

type unicodeString struct {
	length, capacity uint16
	buffer           *uint16
}

type objectAttributes struct {
	length     uint32
	root       syscall.Handle
	name       *unicodeString
	attributes uint32
	security   uintptr
	quality    uintptr
}

type ioStatus struct {
	status, information uintptr
}

// Open resolves only local drive paths. Opening the complete relative path
// against a volume handle lets the kernel refuse reparses at every component.
// No file content is read until the returned handle has been checked.
func Open(path string) (*os.File, error) {
	drive, relative, err := windowsPath(path)
	if err != nil {
		return nil, err
	}
	rootName, err := volumeDevice(drive)
	if err != nil {
		return nil, err
	}
	root, err := openNT(0, rootName, fileTraverse|fileReadAttributes, fileDirectory)
	if err != nil {
		return nil, err
	}
	defer syscall.CloseHandle(root)
	if !diskHandle(root, true) {
		return nil, ErrNonregular
	}

	handle, err := openNT(root, relative, syscall.GENERIC_READ, fileNonDirectory|fileOpenReparse)
	if err != nil {
		return nil, err
	}
	if !diskHandle(handle, false) {
		syscall.CloseHandle(handle)
		return nil, ErrNonregular
	}
	file := os.NewFile(uintptr(handle), "input file")
	if file == nil {
		syscall.CloseHandle(handle)
		return nil, errOpen
	}
	return file, nil
}

func windowsPath(path string) (drive, relative string, err error) {
	path = strings.ReplaceAll(path, "/", `\`)
	volume := filepath.VolumeName(path)
	if path == "" || strings.HasSuffix(path, `\`) ||
		(volume != "" && (!driveLetter(volume) || !strings.HasPrefix(path[len(volume):], `\`))) {
		return "", "", ErrNonregular
	}
	for part := range strings.SplitSeq(strings.TrimPrefix(path[len(volume):], `\`), `\`) {
		if part == "." {
			continue
		}
		// IsLocal rejects DOS devices. The additional checks avoid alternate
		// streams, native namespace syntax, wildcards and legacy name aliases.
		if !filepath.IsLocal(part) || part == ".." || strings.ContainsAny(part, `<>:"|?*`) ||
			strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return "", "", ErrNonregular
		}
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", "", errOpen
	}
	volume = filepath.VolumeName(absolute)
	if !driveLetter(volume) || len(absolute) < 4 || absolute[2] != '\\' {
		return "", "", ErrNonregular
	}
	return volume, absolute[3:], nil
}

func driveLetter(volume string) bool {
	return len(volume) == 2 && volume[1] == ':' &&
		((volume[0] >= 'A' && volume[0] <= 'Z') || (volume[0] >= 'a' && volume[0] <= 'z'))
}

func volumeDevice(drive string) (string, error) {
	name, err := syscall.UTF16PtrFromString(drive)
	if err != nil {
		return "", errOpen
	}
	buf := make([]uint16, 4096)
	n, _, _ := queryDOSDevice.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 || n > uintptr(len(buf)) {
		return "", errOpen
	}
	device := syscall.UTF16ToString(buf[:n])
	// Use the resolved native device directly. DOS mappings to UNC paths,
	// substituted directories and device namespaces never reach NtCreateFile.
	number, ok := strings.CutPrefix(device, `\Device\HarddiskVolume`)
	if !ok || number == "" || strings.Trim(number, "0123456789") != "" {
		return "", ErrNonregular
	}
	return device + `\`, nil
}

func openNT(root syscall.Handle, name string, access, options uint32) (syscall.Handle, error) {
	wide, err := syscall.UTF16FromString(name)
	if err != nil || len(wide) > 32767 {
		return 0, errOpen
	}
	path := unicodeString{length: uint16(2 * (len(wide) - 1)), capacity: uint16(2 * len(wide)), buffer: &wide[0]}
	attr := objectAttributes{root: root, name: &path, attributes: objCaseInsensitive | objDontReparse}
	attr.length = uint32(unsafe.Sizeof(attr))
	var handle syscall.Handle
	var status ioStatus
	result, _, _ := ntCreateFile.Call(uintptr(unsafe.Pointer(&handle)), uintptr(access|syscall.SYNCHRONIZE),
		uintptr(unsafe.Pointer(&attr)), uintptr(unsafe.Pointer(&status)), 0, 0,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		fileOpenExisting, uintptr(options|fileSynchronous|fileCompleteOplock), 0, 0)
	runtime.KeepAlive(wide)
	if result != 0 || handle == 0 || handle == syscall.InvalidHandle {
		if handle != 0 && handle != syscall.InvalidHandle {
			syscall.CloseHandle(handle)
		}
		return 0, errOpen
	}
	return handle, nil
}

func diskHandle(handle syscall.Handle, directory bool) bool {
	kind, err := syscall.GetFileType(handle)
	if err != nil || kind != syscall.FILE_TYPE_DISK {
		return false
	}
	var info syscall.ByHandleFileInformation
	if syscall.GetFileInformationByHandle(handle, &info) != nil {
		return false
	}
	attrs := info.FileAttributes
	return attrs&(syscall.FILE_ATTRIBUTE_REPARSE_POINT|fileAttributeDevice) == 0 &&
		(attrs&syscall.FILE_ATTRIBUTE_DIRECTORY != 0) == directory
}
