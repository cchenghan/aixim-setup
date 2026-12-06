//go:build !darwin && !windows

package main

import "errors"

func pickConfigDirectory(client string) (string, error) {
	return "", errors.New("当前系统请直接输入配置文件夹或配置文件的完整路径。")
}
