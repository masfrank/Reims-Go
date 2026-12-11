//go:build windows

package proxyhost

import (
	"os/exec"
	"syscall"
)

const createNoWindowFlag = 0x08000000

func configureCoreCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindowFlag,
	}
}
