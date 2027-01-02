//go:build !linux

package main

import "errors"

func runLazyTUI() error { return errors.New("lazy is available on Linux terminals") }
