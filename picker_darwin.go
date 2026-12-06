package main

/*
#include <stdlib.h>
int aiximSelectConfigFolder(int codex, char **path);
*/
import "C"

import (
	"errors"
	"unsafe"
)

func pickConfigDirectory(client string) (string, error) {
	var codex C.int
	if client == "codex" {
		codex = 1
	}
	var path *C.char
	result := C.aiximSelectConfigFolder(codex, &path)
	if path != nil {
		defer C.free(unsafe.Pointer(path))
	}
	switch {
	case result == 0:
		return "", nil
	case result == 1 && path != nil:
		return C.GoString(path), nil
	default:
		return "", errors.New("无法读取所选文件夹，请输入配置目录的完整路径。")
	}
}
