//go:build !linux

package k8s

import "os/exec"

// stopWithCulture does nothing here. Only Linux can tie a command to the program that started it.
func stopWithCulture(*exec.Cmd) {}
