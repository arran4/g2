//go:build !linux

package main

import "errors"

func runMaintenanceTUI() error {
	return errors.New("maintenance is available on Linux terminals")
}
