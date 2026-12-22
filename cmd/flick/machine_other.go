//go:build !windows

package main

import "os"

func machineID() string {
	b, _ := os.ReadFile("/etc/machine-id")
	return string(b)
}

func storeDataDir() string { return "" }
