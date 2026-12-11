//go:build !windows

package proxyhost

import "os/exec"

func configureCoreCommand(_ *exec.Cmd) {}

func attachCoreJob(_ *exec.Cmd) func() { return nil }
