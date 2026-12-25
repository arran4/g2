package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/arran4/g2"
)

func (cfg *MainArgConfig) cmdOverlayEbuild(args []string) error {
	fs := flag.NewFlagSet("overlay ebuild", flag.ExitOnError)
	fs.Usage = func() {
		fmt.Printf("Usage: g2 overlay ebuild <subcommand>\n")
		fmt.Printf("\tmove <from> <to>\t\tRecord a package move in profiles/updates\n")
		fmt.Printf("\tslotmove <package> <from> <to>\tRecord a slot move in profiles/updates\n")
		fmt.Printf("\tinstall [flags] <ebuild.ebuild> [overlay path if not .] -- [FILES..]\tInstall an ebuild into an overlay\n")
	}

	if err := fs.Parse(args); err != nil {
		return err
	}

	if fs.NArg() == 0 {
		fs.Usage()
		return fmt.Errorf("missing subcommand for overlay ebuild")
	}

	subcmd := fs.Arg(0)
	switch subcmd {
	case "move":
		return cfg.cmdOverlayEbuildMove(fs.Args()[1:])
	case "slotmove":
		return cfg.cmdOverlayEbuildSlotmove(fs.Args()[1:])
	case "install":
		return cfg.cmdOverlayEbuildInstall(fs.Args()[1:])
	default:
		fs.Usage()
		return fmt.Errorf("unknown overlay ebuild subcommand: %s", subcmd)
	}
}

func getQuarterFileForDate(date time.Time) string {
	quarter := (date.Month()-1)/3 + 1
	year := date.Year()
	return fmt.Sprintf("%dQ-%d", quarter, year)
}

func appendUpdateFile(date time.Time, newMove *g2.PackageMove, newSlotMove *g2.PackageSlotMove) error {
	quarterFile := getQuarterFileForDate(date)
	updatesDir := filepath.Join("profiles", "updates")

	if err := os.MkdirAll(updatesDir, 0755); err != nil {
		return fmt.Errorf("creating updates dir: %w", err)
	}

	updatesPath := filepath.Join(updatesDir, quarterFile)

	skipMove := false
	skipSlotMove := false

	if stat, err := os.Stat(updatesPath); err == nil {
		// Parse existing updates in the current quarter file to check for duplicates
		parsed, err := g2.ParseUpdatesFile(updatesPath)
		if err != nil {
			return fmt.Errorf("reading existing quarter file %s: %w", updatesPath, err)
		}
		if parsed != nil {
			if newMove != nil {
				for _, m := range parsed.Moves {
					if m.Old == newMove.Old && m.New == newMove.New {
						log.Printf("Update already exists, skipping: move %s -> %s in %s", newMove.Old, newMove.New, updatesPath)
						skipMove = true
						break
					}
				}
			}
			if newSlotMove != nil {
				for _, m := range parsed.SlotMoves {
					if m.Package == newSlotMove.Package && m.Old == newSlotMove.Old && m.New == newSlotMove.New {
						log.Printf("Update already exists, skipping: slotmove %s %s -> %s in %s", newSlotMove.Package, newSlotMove.Old, newSlotMove.New, updatesPath)
						skipSlotMove = true
						break
					}
				}
			}
		}

		if (!skipMove && newMove != nil) || (!skipSlotMove && newSlotMove != nil) {
			// Check if file ends with newline
			if stat.Size() > 0 {
				f, err := os.Open(updatesPath)
				if err != nil {
					return fmt.Errorf("opening updates file for newline check %s: %w", updatesPath, err)
				}
				buf := make([]byte, 1)
				_, err = f.ReadAt(buf, stat.Size()-1)
				_ = f.Close()
				if err != nil {
					return fmt.Errorf("reading final byte of updates file %s: %w", updatesPath, err)
				}
				if buf[0] != '\n' {
					// We need to prepend a newline
					f, err := os.OpenFile(updatesPath, os.O_WRONLY|os.O_APPEND, 0644)
					if err != nil {
						return fmt.Errorf("opening updates file to append newline %s: %w", updatesPath, err)
					}
					if _, err := f.WriteString("\n"); err != nil {
						_ = f.Close()
						return fmt.Errorf("writing newline separator to updates file %s: %w", updatesPath, err)
					}
					if err := f.Close(); err != nil {
						return fmt.Errorf("closing updates file after appending newline %s: %w", updatesPath, err)
					}
				}
			}
		}
	}

	if (newMove == nil || skipMove) && (newSlotMove == nil || skipSlotMove) {
		return nil
	}

	f, err := os.OpenFile(updatesPath, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0644)
	if err != nil {
		return fmt.Errorf("opening updates file %s: %w", updatesPath, err)
	}
	defer func() { _ = f.Close() }()

	if newMove != nil && !skipMove {
		if _, err := fmt.Fprintf(f, "move %s %s\n", newMove.Old, newMove.New); err != nil {
			return err
		}
		log.Printf("Recorded move %s -> %s for effective date %s in %s", newMove.Old, newMove.New, date.Format(time.DateOnly), updatesPath)
	}

	if newSlotMove != nil && !skipSlotMove {
		if _, err := fmt.Fprintf(f, "slotmove %s %s %s\n", newSlotMove.Package, newSlotMove.Old, newSlotMove.New); err != nil {
			return err
		}
		log.Printf("Recorded slotmove for %s: %s -> %s for effective date %s in %s", newSlotMove.Package, newSlotMove.Old, newSlotMove.New, date.Format(time.DateOnly), updatesPath)
	}

	return nil
}

func (cfg *MainArgConfig) cmdOverlayEbuildMove(args []string) error {
	fs := flag.NewFlagSet("overlay ebuild move", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dateStr := fs.String("date", "", "Effective date of the move in YYYY-MM-DD format (defaults to current date)")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return &ExitError{Code: 2, Err: err}
	}

	positional := fs.Args()
	if len(positional) != 2 {
		return fmt.Errorf("usage: g2 overlay ebuild move <from> <to>")
	}

	date := time.Now()
	if *dateStr != "" {
		var err error
		date, err = time.Parse(time.DateOnly, *dateStr)
		if err != nil {
			return fmt.Errorf("invalid date format %q, expected YYYY-MM-DD: %w", *dateStr, err)
		}
	}

	oldPkg := positional[0]
	newPkg := positional[1]

	return appendUpdateFile(date, &g2.PackageMove{Old: oldPkg, New: newPkg}, nil)
}

func (cfg *MainArgConfig) cmdOverlayEbuildSlotmove(args []string) error {
	fs := flag.NewFlagSet("overlay ebuild slotmove", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dateStr := fs.String("date", "", "Effective date of the move in YYYY-MM-DD format (defaults to current date)")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return &ExitError{Code: 2, Err: err}
	}

	positional := fs.Args()
	if len(positional) != 3 {
		return fmt.Errorf("usage: g2 overlay ebuild slotmove <package> <from> <to>")
	}

	date := time.Now()
	if *dateStr != "" {
		var err error
		date, err = time.Parse(time.DateOnly, *dateStr)
		if err != nil {
			return fmt.Errorf("invalid date format %q, expected YYYY-MM-DD: %w", *dateStr, err)
		}
	}

	pkg := positional[0]
	oldSlot := positional[1]
	newSlot := positional[2]

	return appendUpdateFile(date, nil, &g2.PackageSlotMove{Package: pkg, Old: oldSlot, New: newSlot})
}

func (cfg *MainArgConfig) cmdOverlayEbuildInstall(args []string) error {
	fs := flag.NewFlagSet("overlay ebuild install", flag.ExitOnError)
	categoryFlag := fs.String("category", "", "The category for the ebuild")
	if err := fs.Parse(args); err != nil {
		return err
	}

	var positionalArgs []string
	var fileArgs []string
	foundDashDash := false

	fsArgs := fs.Args()
	for i, arg := range fsArgs {
		if arg == "--" {
			positionalArgs = fsArgs[:i]
			fileArgs = fsArgs[i+1:]
			foundDashDash = true
			break
		}
	}

	if !foundDashDash {
		positionalArgs = fsArgs
	}

	if len(positionalArgs) < 1 || len(positionalArgs) > 2 {
		return fmt.Errorf("usage: g2 overlay ebuild install [flags] <ebuild.ebuild> [overlay path if not .] -- [FILES..]")
	}
	canonical := []string{}
	if *categoryFlag != "" {
		canonical = append(canonical, "--category", *categoryFlag)
	}
	if len(positionalArgs) == 2 {
		canonical = append(canonical, "--repo", positionalArgs[1])
	}
	for _, file := range fileArgs {
		canonical = append(canonical, "--file", file+"="+filepath.Base(file))
	}
	canonical = append(canonical, positionalArgs[0])
	return (&CmdEbuildArgConfig{MainArgConfig: cfg}).cmdEbuildInstall(canonical)
}
