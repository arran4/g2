//go:build linux

package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

func lazyRootOwned(info fs.FileInfo, dir bool) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == 0 && info.Mode().Perm()&0022 == 0 && ((dir && info.IsDir()) || (!dir && info.Mode().IsRegular() && stat.Nlink == 1))
}
func lazySafeUseDir(dir string) error {
	for _, p := range []string{"/etc", "/etc/portage", dir} {
		info, err := os.Lstat(p)
		if err != nil || !lazyRootOwned(info, true) {
			return fmt.Errorf("not a real root-owned non-writable configuration directory: %s", p)
		}
	}
	return nil
}
func lazySafeUseRead(file string) ([]byte, error) {
	info, err := os.Lstat(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !lazyRootOwned(info, false) || info.Size() > 1024*1024 {
		return nil, errors.New("refusing non-G2, linked, writable or oversized package.use file")
	}
	f, err := os.OpenFile(file, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) || !lazyRootOwned(actual, false) {
		return nil, errors.New("package.use file changed")
	}
	b, err := io.ReadAll(io.LimitReader(f, 1024*1024+1))
	if err != nil || len(b) > 1024*1024 {
		return nil, errors.New("could not read bounded package.use file")
	}
	if len(b) == 0 {
		return nil, errors.New("refusing to replace existing empty unmanaged file")
	}
	return b, nil
}
func lazyWriteUse(file, expected string, data []byte, read func(string) ([]byte, error)) error {
	b, err := read(file)
	if err != nil || lazyUseHash(b) != expected {
		return errors.New("package.use changed; reopen wizard")
	}
	temp, err := os.CreateTemp(filepath.Dir(file), ".g2-lazy-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if err := temp.Chmod(0644); err != nil {
		temp.Close()
		return err
	}
	if _, err = temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err = temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err = temp.Close(); err != nil {
		return err
	}
	b, err = read(file)
	if err != nil || lazyUseHash(b) != expected {
		return errors.New("package.use changed; refusing overwrite")
	}
	if err = os.Rename(temp.Name(), file); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(file))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
func (cfg *MainArgConfig) cmdLazyUseApply(args []string) error {
	if os.Geteuid() != 0 {
		return errors.New("package USE edit requires root; run from wizard")
	}
	if len(args) < 2 || len(args[0]) != 64 || !lazyBareAtom.MatchString(args[1]) {
		return errors.New("invalid package USE edit; run from wizard")
	}
	expected, atom := args[0], args[1]
	d := lazyDiscovery{query: actualLazyQuery, readFile: lazySafeUseRead}
	if err := lazySafeUseDir(lazyUseDir); err != nil {
		return err
	}
	before, data, err := lazyReadUse(d)
	if err != nil {
		return err
	}
	if lazyUseHash(before) != expected {
		return errors.New("package.use changed; reopen wizard")
	}
	flags, err := lazyUseFlags(d, atom)
	if err != nil {
		return err
	}
	allowed := map[string]lazyUseFlag{}
	for _, f := range flags {
		allowed[f.name] = f
	}
	desired := map[string]string{}
	for _, arg := range args[2:] {
		name, state := arg, "+"
		if strings.HasPrefix(arg, "-") {
			name, state = arg[1:], "-"
		}
		if !lazyFlagName.MatchString(name) || desired[name] != "" {
			return errors.New("invalid or duplicate flag")
		}
		desired[name] = state
	}
	for name, state := range desired {
		f, ok := allowed[name]
		if data[atom][name] != state && (!ok || f.effective == "M" || f.effective == "F") {
			return fmt.Errorf("flag %s missing, masked or forced", name)
		}
	}
	for name := range data[atom] {
		if desired[name] == "" {
			f, ok := allowed[name]
			if !ok || f.effective == "M" || f.effective == "F" {
				return fmt.Errorf("flag %s unavailable; review managed file manually", name)
			}
		}
	}
	fmt.Printf("Write only %s for %s? [y/N] ", lazyUseFile, atom)
	answer, err := readLazyLine(os.Stdin)
	if err != nil || !strings.EqualFold(strings.TrimSpace(answer), "y") {
		return errors.New("package USE change cancelled; no write")
	}
	// Recheck the on-disk bytes immediately before the atomic replacement.
	data[atom] = desired
	proposed := lazyUseBytes(data)
	if err := lazyWriteUse(lazyUseFile, expected, proposed, lazySafeUseRead); err != nil {
		return err
	}
	b, err := lazySafeUseRead(lazyUseFile)
	if err != nil || lazyUseHash(b) != lazyUseHash(proposed) {
		return errors.New("package.use written; readback failed; inspect before merging")
	}
	after, err := lazyUseFlags(d, atom)
	if err != nil {
		return errors.New("package.use written; unable to verify active flags; inspect before merging")
	}
	verified := map[string]string{}
	for _, f := range after {
		verified[f.name] = f.effective
	}
	for name, wanted := range desired {
		if verified[name] != wanted {
			return fmt.Errorf("package.use written, but %s not verified as %s (observed %q); inspect before merging", name, wanted, verified[name])
		}
	}
	fmt.Println("Verified managed file and active requested flags. No package merge was attempted.")
	return nil
}
