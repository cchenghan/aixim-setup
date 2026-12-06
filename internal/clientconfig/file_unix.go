//go:build !windows

package clientconfig

import (
	"errors"
	"os"
	"syscall"
)

func ensurePrivateDir(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return errors.New("无法创建本机配置恢复目录")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return errors.New("本机配置恢复目录必须仅当前用户可访问，且不能是符号链接")
	}
	return nil
}

func grabLock(file *os.File) error {
	return syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}

func replaceFile(source, dest string) error {
	return os.Rename(source, dest)
}

func syncDir(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func checkWriteAccess(dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if info.Mode().Perm()&0222 == 0 {
		return os.ErrPermission
	}
	return syscall.Access(dir, 3) // W_OK | X_OK
}
