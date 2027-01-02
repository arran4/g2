//go:build !linux

package main

import "errors"

func runLazyTUI() error { return errors.New("lazy is available on Linux terminals") }

func (cfg *MainArgConfig) cmdLazyUseApply(args []string) error {
	return errors.New("USE editing is available on Linux")
}
