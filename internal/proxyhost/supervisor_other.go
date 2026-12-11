//go:build !windows

package proxyhost

import "os/exec"

func configureCoreCommand(_ *exec.Cmd) {}
