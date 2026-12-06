//go:build !darwin && !windows

package main

import (
	"errors"
	"fmt"
	"os"
)

var errUnsupported = errors.New("配置工具桌面窗口支持 macOS 和 Windows。")

func showWindow(string) error             { return errUnsupported }
func displayError(message string)         { fmt.Fprintln(os.Stderr, message) }
func detectTarget(id string) launchTarget { return launchTarget{cli: detectCLI(id)} }
func openDefault(string) error            { return errUnsupported }
func openTarget(launchTarget) error       { return errUnsupported }
