package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var lazyBareAtom = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+_.-]*/[A-Za-z0-9][A-Za-z0-9+_.-]*$`)
var lazyFlagName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_+@.-]*$`)
var lazyUseLine = regexp.MustCompile(`^\s*([+\-MF])\s+([+\-MF])\s+([A-Za-z0-9][A-Za-z0-9_+@.-]*)\s*:\s*(.*)$`)

const lazyUseHeader = "# Managed by g2 lazy; only package-specific flags in this file.\n"
const lazyUseDir = "/etc/portage/package.use"
const lazyUseFile = lazyUseDir + "/g2-lazy"

type lazyUseFlag struct{ name, description, effective, installed string }

func lazyParseUse(raw string) []lazyUseFlag {
	var out []lazyUseFlag
	seen := map[string]bool{}
	for _, line := range strings.Split(raw, "\n") {
		m := lazyUseLine.FindStringSubmatch(line)
		if m == nil {
			if len(out) > 0 && strings.HasPrefix(line, "        ") && strings.TrimSpace(line) != "" {
				out[len(out)-1].description += " " + cleanLazyText(line)
			}
			continue
		}
		if seen[m[3]] {
			continue
		}
		seen[m[3]] = true
		out = append(out, lazyUseFlag{name: m[3], description: cleanLazyText(m[4]), effective: m[1], installed: m[2]})
	}
	slices.SortFunc(out, func(a, b lazyUseFlag) int { return strings.Compare(a.name, b.name) })
	return out
}
func lazyUseFlags(d lazyDiscovery, atom string) ([]lazyUseFlag, error) {
	if !lazyBareAtom.MatchString(atom) {
		return nil, errors.New("choose an unversioned package")
	}
	raw, err := d.query("equery", "-C", "-N", "uses", "-f", atom)
	if err != nil {
		return nil, err
	}
	flags := lazyParseUse(raw)
	if len(flags) == 0 {
		return nil, errors.New("No recognised USE flags; equery may be unavailable or package has none")
	}
	return flags, nil
}

type lazyUseData map[string]map[string]string

func lazyParseUseData(b []byte) (lazyUseData, error) {
	out := lazyUseData{}
	if len(b) == 0 {
		return out, nil
	}
	if !strings.HasPrefix(string(b), lazyUseHeader) {
		return nil, errors.New("not a G2-managed package.use file")
	}
	for _, line := range strings.Split(strings.TrimPrefix(string(b), lazyUseHeader), "\n") {
		v := strings.Fields(line)
		if len(v) == 0 {
			continue
		}
		atom := v[0]
		if !lazyBareAtom.MatchString(atom) || len(v) < 2 || out[atom] != nil {
			return nil, errors.New("unrecognised package.use entry")
		}
		out[atom] = map[string]string{}
		for _, flag := range v[1:] {
			state := "+"
			name := flag
			if strings.HasPrefix(flag, "-") {
				name = flag[1:]
				state = "-"
			}
			if !lazyFlagName.MatchString(name) || out[atom][name] != "" {
				return nil, errors.New("unrecognised or duplicate USE flag")
			}
			out[atom][name] = state
		}
	}
	return out, nil
}
func lazyUseBytes(data lazyUseData) []byte {
	var b strings.Builder
	b.WriteString(lazyUseHeader)
	atoms := make([]string, 0, len(data))
	for a := range data {
		atoms = append(atoms, a)
	}
	slices.Sort(atoms)
	for _, a := range atoms {
		flags := []string{}
		for name, state := range data[a] {
			if state == "-" {
				flags = append(flags, "-"+name)
			} else if state == "+" {
				flags = append(flags, name)
			}
		}
		slices.Sort(flags)
		if len(flags) > 0 {
			fmt.Fprintln(&b, a, strings.Join(flags, " "))
		}
	}
	return []byte(b.String())
}
func lazyUseHash(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func lazyReadUse(d lazyDiscovery) ([]byte, lazyUseData, error) {
	root, err := d.query("portageq", "envvar", "PORTAGE_CONFIGROOT")
	if err != nil || strings.TrimSpace(root) != "/" {
		return nil, nil, errors.New("package USE editing requires standard PORTAGE_CONFIGROOT=/")
	}
	read := d.useRead
	if read == nil {
		read = d.readFile
	}
	if read == nil {
		return nil, nil, errors.New("managed file reader unavailable")
	}
	b, err := read(lazyUseFile)
	if errors.Is(err, fs.ErrNotExist) {
		b = nil
		err = nil
	}
	if err != nil {
		return nil, nil, err
	}
	data, err := lazyParseUseData(b)
	return b, data, err
}

var lazyEselectLine = regexp.MustCompile(`^\s*\[([0-9]+)\]\s+(.+?)\s*$`)
var lazyEselectModule = regexp.MustCompile(`^([a-z][a-z0-9_-]*)\b`)

type lazyEselectChoice struct{ number, label string }

func lazyEselectChoices(raw string) []lazyEselectChoice {
	var out []lazyEselectChoice
	for _, line := range strings.Split(raw, "\n") {
		m := lazyEselectLine.FindStringSubmatch(line)
		if m != nil {
			out = append(out, lazyEselectChoice{m[1], cleanLazyText(m[2])})
		}
	}
	return out
}
func lazyEselectModules(raw string) []string {
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		v := strings.TrimSpace(line)
		if m := lazyEselectLine.FindStringSubmatch(v); m != nil {
			v = m[2]
		}
		m := lazyEselectModule.FindStringSubmatch(v)
		if m != nil && (strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")) && !slices.Contains(out, m[1]) {
			out = append(out, m[1])
		}
	}
	return out
}
func lazyToolCommand(step maintenanceStep, title string) lazyPlan {
	return lazyPlan{title: title, merge: []maintenanceStep{step}}
}
func (u *lazyUI) openUse(atom string) {
	u.useAtom = atom
	u.useFlags, u.toolErr = lazyUseFlags(u.discovery, atom)
	u.useOriginal, u.useData, u.useEditErr = lazyReadUse(u.discovery)
	if u.useData == nil {
		u.useData = lazyUseData{}
	}
	u.useSelected = map[string]string{}
	for name, state := range u.useData[atom] {
		u.useSelected[name] = state
	}
	u.show("use-flags")
}
func (u *lazyUI) openUsePicker() {
	u.host = u.discovery.inventory()
	u.packages, u.packageErr = u.discovery.packages(u.host)
	u.filter = ""
	u.show("use-packages")
	u.editing = true
}
func (u *lazyUI) usePlan() (lazyPlan, error) {
	if u.toolErr != nil {
		return lazyPlan{}, u.toolErr
	}
	if u.useEditErr != nil {
		return lazyPlan{}, u.useEditErr
	}
	original := u.useData[u.useAtom]
	if len(original) == len(u.useSelected) {
		equal := true
		for f, v := range original {
			if u.useSelected[f] != v {
				equal = false
			}
		}
		if equal {
			return lazyPlan{}, errors.New("No changes to G2-managed package flags")
		}
	}
	if u.self == "" || !filepath.IsAbs(u.self) {
		return lazyPlan{}, errors.New("G2 executable unavailable")
	}
	args := []string{"lazy-use-apply", lazyUseHash(u.useOriginal), u.useAtom}
	var flags []string
	for n, s := range u.useSelected {
		if s == "-" {
			flags = append(flags, "-"+n)
		} else {
			flags = append(flags, n)
		}
	}
	slices.Sort(flags)
	args = append(args, flags...)
	return lazyToolCommand(maintenanceStepFor(true, u.self, args...), "package.use "+u.useAtom), nil
}
func (u *lazyUI) openEselect() {
	raw, err := u.discovery.query("eselect", "modules", "list")
	u.toolErr = err
	u.modules = lazyEselectModules(raw)
	u.show("eselect")
}
func (u *lazyUI) openModule(name string) {
	// Only commands reported by the installed module can be selected.
	raw, err := u.discovery.query("eselect", name, "help")
	u.toolErr = err
	u.module = name
	u.moduleHelp = raw
	u.moduleList = ""
	u.show("eselect-module")
}
func (u *lazyUI) selectEselect(action string) {
	u.moduleAction = action
	u.moduleValue = ""
	u.moduleLabel = ""
	if action == "set" || action == "read" {
		raw, err := u.discovery.query("eselect", u.module, "list")
		if err != nil {
			u.message = err.Error()
			return
		}
		u.moduleList = raw
		u.show("eselect-choices")
	} else {
		u.show("eselect-plan")
	}
}
func lazyHelpAction(raw, action string) bool {
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && fields[0] == action {
			return true
		}
	}
	return false
}
func (u *lazyUI) eselectPlan() (lazyPlan, error) {
	if u.toolErr != nil {
		return lazyPlan{}, u.toolErr
	}
	if !maintenanceName.MatchString(u.module) {
		return lazyPlan{}, errors.New("invalid module")
	}
	action := u.moduleAction
	if !slices.Contains([]string{"help", "list", "show", "read", "set"}, action) {
		return lazyPlan{}, errors.New("unsupported module action")
	}
	if action != "help" && !lazyHelpAction(u.moduleHelp, action) {
		return lazyPlan{}, errors.New("action not listed by module help")
	}
	args := []string{u.module, action}
	if action == "read" || action == "set" {
		if u.moduleValue == "" {
			return lazyPlan{}, errors.New("choose a specific listed item")
		}
		found := false
		for _, c := range lazyEselectChoices(u.moduleList) {
			if c.number == u.moduleValue && c.label == u.moduleLabel {
				found = true
			}
		}
		if !found {
			return lazyPlan{}, errors.New("listed choice changed")
		}
		args = append(args, u.moduleValue)
	}
	return lazyToolCommand(maintenanceStepFor(action == "set" || action == "read", "eselect", args...), "eselect "+u.module), nil
}
func (u *lazyUI) reverifyTool(plan lazyPlan) error {
	if u.screen == "use-flags" {
		b, _, err := lazyReadUse(u.discovery)
		if err != nil || lazyUseHash(b) != lazyUseHash(u.useOriginal) {
			return errors.New("package.use changed; reopen USE editor")
		}
		flags, err := lazyUseFlags(u.discovery, u.useAtom)
		if err != nil || !slices.Equal(flags, u.useFlags) {
			return errors.New("active USE flags changed; reopen editor")
		}
	} else if u.screen == "eselect-plan" {
		help, err := u.discovery.query("eselect", u.module, "help")
		if err != nil || help != u.moduleHelp {
			return errors.New("module help changed; reopen module")
		}
		if u.moduleAction == "set" || u.moduleAction == "read" {
			raw, err := u.discovery.query("eselect", u.module, "list")
			if err != nil || raw != u.moduleList {
				return errors.New("module list changed; choose again")
			}
		}
	}
	return nil
}
