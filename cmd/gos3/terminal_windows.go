package main

import (
	"golang.org/x/sys/windows"
	"os"
)

func terminalFD(f *os.File) bool {
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(f.Fd()), &mode) == nil
}
