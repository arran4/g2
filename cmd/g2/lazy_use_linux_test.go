//go:build linux

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLazyUseGuardedWrite(t *testing.T) {
	file := filepath.Join(t.TempDir(), "managed")
	old := []byte(lazyUseHeader + "app-misc/a old\n")
	next := []byte(lazyUseHeader + "app-misc/a new\n")
	if err := os.WriteFile(file, old, 0644); err != nil {
		t.Fatal(err)
	}
	if err := lazyWriteUse(file, lazyUseHash([]byte("wrong")), next, os.ReadFile); err == nil {
		t.Fatal("stale hash accepted")
	}
	if b, e := os.ReadFile(file); e != nil || string(b) != string(old) {
		t.Fatal("stale write changed file")
	}
	reads := 0
	if err := lazyWriteUse(file, lazyUseHash(old), next, func(p string) ([]byte, error) {
		reads++
		if reads == 2 {
			return []byte("changed"), nil
		}
		return os.ReadFile(p)
	}); err == nil {
		t.Fatal("late conflict accepted")
	}
	if err := lazyWriteUse(file, lazyUseHash(old), next, os.ReadFile); err != nil {
		t.Fatal(err)
	}
	if b, e := os.ReadFile(file); e != nil || string(b) != string(next) {
		t.Fatal("readback mismatch")
	}
	if err := lazyWriteUse(file, lazyUseHash(old), next, os.ReadFile); err == nil {
		t.Fatal("replay overwritten")
	}
}
