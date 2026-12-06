package clientconfig

import (
	"errors"
	"os"
	"os/user"
	"runtime"
	"syscall"
	"unsafe"
)

var (
	kernel          = syscall.NewLazyDLL("kernel32.dll")
	advapi          = syscall.NewLazyDLL("advapi32.dll")
	lockFileEx      = kernel.NewProc("LockFileEx")
	moveFileEx      = kernel.NewProc("MoveFileExW")
	localFree       = kernel.NewProc("LocalFree")
	convertSD       = advapi.NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
	setFileSecurity = advapi.NewProc("SetFileSecurityW")
)

func ensurePrivateDir(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return errors.New("无法创建本机配置恢复目录")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		return errors.New("本机配置恢复目录不能是符号链接")
	}
	operator, err := user.Current()
	if err != nil {
		return errors.New("无法确定 Windows 用户身份")
	}
	sddl, err := syscall.UTF16PtrFromString("D:P(A;OICI;FA;;;" + operator.Uid + ")(A;OICI;FA;;;SY)")
	if err != nil {
		return errors.New("无法建立 Windows 本机凭据权限")
	}
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return errors.New("Windows 本机凭据路径无效")
	}
	var sd uintptr
	ok, _, _ := convertSD.Call(uintptr(unsafe.Pointer(sddl)), 1, uintptr(unsafe.Pointer(&sd)), 0)
	if ok == 0 {
		return errors.New("无法建立 Windows 本机凭据权限")
	}
	defer localFree.Call(sd)
	// DACL_SECURITY_INFORMATION | PROTECTED_DACL_SECURITY_INFORMATION.
	ok, _, _ = setFileSecurity.Call(uintptr(unsafe.Pointer(name)), 0x80000004, sd)
	if ok == 0 {
		return errors.New("无法限制 Windows 本机凭据目录的访问权限")
	}
	return nil
}

func grabLock(file *os.File) error {
	var offset syscall.Overlapped
	// LOCKFILE_EXCLUSIVE_LOCK | LOCKFILE_FAIL_IMMEDIATELY.
	ok, _, err := lockFileEx.Call(file.Fd(), 3, 0, 1, 0, uintptr(unsafe.Pointer(&offset)))
	runtime.KeepAlive(file)
	if ok == 0 {
		return err
	}
	return nil
}

func replaceFile(source, dest string) error {
	src, err := syscall.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	dst, err := syscall.UTF16PtrFromString(dest)
	if err != nil {
		return err
	}
	// MOVEFILE_REPLACE_EXISTING | MOVEFILE_WRITE_THROUGH.
	ok, _, err := moveFileEx.Call(uintptr(unsafe.Pointer(src)), uintptr(unsafe.Pointer(dst)), 9)
	if ok == 0 {
		return err
	}
	return nil
}

func syncDir(string) error { return nil }

func checkWriteAccess(dir string) error {
	path, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	const addFile = 2
	const backupSemantics = 0x02000000
	handle, err := syscall.CreateFile(path, addFile, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil, syscall.OPEN_EXISTING, backupSemantics, 0)
	if err != nil {
		return err
	}
	return syscall.CloseHandle(handle)
}
