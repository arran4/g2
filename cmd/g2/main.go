package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/arran4/g2"
	"io/fs"
	"log"
	"net/http"
	_ "net/http/pprof"
	"os"
	"path/filepath"
	"strings"
)

var version = "dev"

type MainArgConfig struct {
	Args []string
}

// ExitError is a custom error that can be returned by commands to exit with a specific code silently or with an error.
type ExitError struct {
	Code int
	Err  error
}

func (e *ExitError) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	return fmt.Sprintf("exit status %d", e.Code)
}

func (e *ExitError) Unwrap() error {
	return e.Err
}

func main() {
	go func() {
		log.Println(http.ListenAndServe("localhost:6060", nil))
	}()
	fs := flag.NewFlagSet("", flag.ExitOnError)
	cfg := &MainArgConfig{
		Args: []string{os.Args[0]},
	}
	fs.Usage = func() {
		fmt.Printf("Usage:\n")
		fmt.Printf("\t%s\n", strings.Join(cfg.Args, " "))
		fmt.Printf("\t\t %s \t\t %s\n", "manifest", "commands relating to Manifest files")
		fmt.Printf("\t\t %s \t\t %s\n", "versions", "commands relating to version utilities")
		fmt.Printf("\t\t %s \t\t %s\n", "metadata", "commands relating to metadata.xml files")
		fmt.Printf("\t\t %s \t\t %s\n", "masks", "inspect, audit, and manage package mask configuration")
		fmt.Printf("\t\t %s \t\t %s\n", "ebuild", "commands relating to ebuild files")
		fmt.Printf("\t\t %s \t\t %s\n", "overlay", "commands relating to a single overlay")
		fmt.Printf("\t\t %s \t\t %s\n", "overlays", "commands relating to multiple overlays")
		fmt.Printf("\t\t %s \t\t %s\n", "lint", "lints the repository for errors (supports optional target packages)")
		fmt.Printf("\t\t %s \t\t %s\n", "use", "commands relating to USE flags, use.desc, and use.local.desc")
		fmt.Printf("\t\t %s \t\t %s\n", "site", "commands relating to static sites")
		fmt.Printf("\t\t %s \t\t %s\n", "cache", "commands relating to md5-dict/cache")
		fmt.Printf("\t\t %s \t\t %s\n", "pkg-desc-index", "commands relating to pkg_desc_index")
		fmt.Printf("\t\t %s \t\t %s\n", "dev", "tools for developers and agents")
		fmt.Printf("\t\t %s \t\t %s\n", "package", "commands relating to packages and search indexing")
		fmt.Printf("\t\t %s \t\t %s\n", "eclass", "commands relating to eclasses")
		fmt.Printf("\t\t %s \t\t %s\n", "arch", "commands relating to architectures")
		fmt.Printf("\t\t %s \t\t %s\n", "profile", "commands relating to profiles")
		fmt.Printf("\t\t %s \t\t %s\n", "repos-conf", "commands relating to repos.conf")
		fmt.Printf("\t\t %s \t\t %s\n", "make-conf", "commands relating to make.conf")
		fmt.Printf("\t\t %s \t\t %s\n", "conf", "commands relating to portage configuration")
		fmt.Printf("\t\t %s \t\t %s\n", "skill", "manage agent skills")
		fmt.Printf("\t\t %s \t\t %s\n", "world", "manage the portage world file via TUI")
		fmt.Printf("\t\t %s \t\t %s\n", "pipeline", "evaluates a data extraction pipeline expression")
	}
	if err := fs.Parse(os.Args); err != nil {
		log.Printf("Flag parse error: %s", err)
		os.Exit(1)
		return
	}
	if fs.NArg() <= 1 {
		log.Printf("Please specify an argument, try -help for help")
		os.Exit(1)
		return
	}

	cmd := fs.Arg(1)
	cfg.Args = append(cfg.Args, cmd)
	var err error
	logPrefix := cmd
	switch cmd {
	case "skill":
		err = cfg.cmdSkill(fs.Args()[2:])
	case "masks":
		err = cfg.cmdMasks(fs.Args()[2:])
	case "conf":
		err = cfg.cmdConf(fs.Args()[2:])
	case "arch":
		err = cfg.cmdArch(fs.Args()[2:])
	case "profile":
		err = ProfileCommand(fs.Args()[2:])
	case "repos-conf":
		err = cfg.cmdReposConf(fs.Args()[2:])
	case "make-conf":
		err = cfg.cmdMakeConf(fs.Args()[2:])
	case "world":
		err = cfg.cmdWorld(fs.Args()[2:])
	case "manifest":
		logPrefix = "generate"
		err = cfg.cmdManifest(fs.Args()[2:])
	case "layout-conf":
		err = cfg.cmdLayoutConf(fs.Args()[2:])
	case "versions":
		err = cfg.CmdVersions(fs.Args()[2:])
	case "metadata":
		err = cfg.cmdMetadata(fs.Args()[2:])
	case "ebuild":
		err = cfg.cmdEbuild(fs.Args()[2:])
	case "overlay":
		err = cfg.cmdOverlay(fs.Args()[2:])
	case "overlays":
		err = cfg.cmdOverlays(fs.Args()[2:])
	case "lint":
		err = cfg.cmdLint(fs.Args()[2:])
	case "use":
		err = cfg.cmdUse(fs.Args()[2:])
	case "pipeline":
		err = cfg.cmdPipeline(fs.Args()[2:])
	case "site":
		err = cfg.cmdSite(fs.Args()[2:])
	case "cache":
		err = cfg.cmdCache(fs.Args()[2:])
	case "pkg-desc-index":
		err = cfg.cmdPkgDescIndex(fs.Args()[2:])
	case "package":
		err = cfg.cmdPackage(fs.Args()[2:])
	case "eclass":
		err = cfg.cmdEclass(fs.Args()[2:])
	case "dev":
		err = cmdDev()
	case "help", "-help", "--help":
		fs.Usage()
		return
	default:
		fmt.Printf("Unknown command %s\n", cmd)
		fs.Usage()
		return
	}

	if err != nil {
		var exitErr *ExitError
		if errors.As(err, &exitErr) {
			if exitErr.Err != nil {
				log.Printf("%s error: %s", logPrefix, exitErr.Err)
			}
			os.Exit(exitErr.Code)
		}
		log.Printf("%s error: %s", logPrefix, err)
		os.Exit(1)
	}
}

type CmdManifestArgConfig struct {
	*MainArgConfig
}

func (cfg *MainArgConfig) cmdManifest(args []string) error {
	fs := flag.NewFlagSet("", flag.ExitOnError)
	fs.Usage = func() {
		fmt.Printf("Usage:\n")
		fmt.Printf("\t%s\n", strings.Join(cfg.Args, " "))
		fmt.Printf("\t\t %s \t\t %s\n", "upsert-from-url", "To update or insert Manifest entries streamed from a URL")
		fmt.Printf("\t\t %s \t\t %s\n", "verify", "To verify the manifest against ebuild files")
		fmt.Printf("\t\t %s \t\t %s\n", "clean", "To clean up the manifest from unused entries")
	}

	config := &CmdManifestArgConfig{
		MainArgConfig: cfg,
	}

	// Flags for checksums, shared across commands if needed, or specific to upsert
	blake2b := fs.Bool("blake2b", true, "Calculate BLAKE2B checksum")
	blake2s := fs.Bool("blake2s", false, "Calculate BLAKE2S checksum")
	md5 := fs.Bool("md5", false, "Calculate MD5 checksum")
	rmd160 := fs.Bool("rmd160", false, "Calculate RMD160 checksum")
	sha1 := fs.Bool("sha1", false, "Calculate SHA1 checksum")
	sha256 := fs.Bool("sha256", false, "Calculate SHA256 checksum")
	sha3_256 := fs.Bool("sha3_256", false, "Calculate SHA3_256 checksum")
	sha3_512 := fs.Bool("sha3_512", false, "Calculate SHA3_512 checksum")
	sha512 := fs.Bool("sha512", true, "Calculate SHA512 checksum")

	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("parsing flags: %w", err)
	}

	if fs.NArg() == 0 {
		fs.Usage()
		return fmt.Errorf("missing subcommand")
	}

	cmd := fs.Arg(0)
	cfg.Args = append(cfg.Args, cmd)

	getHashes := func() []string {
		hashes := make([]string, 0)
		if *blake2b {
			hashes = append(hashes, g2.HashBlake2b)
		}
		if *blake2s {
			hashes = append(hashes, g2.HashBlake2s)
		}
		if *md5 {
			hashes = append(hashes, g2.HashMd5)
		}
		if *rmd160 {
			hashes = append(hashes, g2.HashRmd160)
		}
		if *sha1 {
			hashes = append(hashes, g2.HashSha1)
		}
		if *sha256 {
			hashes = append(hashes, g2.HashSha256)
		}
		if *sha3_256 {
			hashes = append(hashes, g2.HashSha3_256)
		}
		if *sha3_512 {
			hashes = append(hashes, g2.HashSha3_512)
		}
		if *sha512 {
			hashes = append(hashes, g2.HashSha512)
		}
		return hashes
	}

	switch cmd {
	case "upsert-from-url":
		urlArgs := fs.Args()[1:]
		hashes := getHashes()
		if len(urlArgs) >= 3 {
			ebuildDirOrFile := urlArgs[2]
			dir := filepath.Dir(ebuildDirOrFile)
			if filepath.Base(ebuildDirOrFile) == "Manifest" {
				dir = filepath.Dir(ebuildDirOrFile)
			}
			repoDir := filepath.Dir(filepath.Dir(dir)) // Assuming category/package
			layoutConfPath := filepath.Join(repoDir, "metadata", "layout.conf")
			if lc, err := g2.ParseLayoutConf(layoutConfPath); err == nil {
				if manifestHashes := lc.GetValuesAsSlice("manifest-hashes"); len(manifestHashes) > 0 {
					hashes = manifestHashes
				}
			}
		}
		if err := config.cmdUpsertFromUrl(urlArgs, hashes); err != nil {
			urlStr := ""
			if len(urlArgs) > 0 {
				urlStr = " " + urlArgs[0]
			}
			return &ExitError{Code: 1, Err: fmt.Errorf("upsert file from url%s: %w", urlStr, err)}
		}
	case "verify":
		verifyArgs := fs.Args()[1:]
		hashes := getHashes()
		if err := config.cmdVerify(verifyArgs, hashes); err != nil {
			return fmt.Errorf("verify manifest: %w", err)
		}
	case "clean":
		cleanArgs := fs.Args()[1:]
		if err := config.cmdClean(cleanArgs); err != nil {
			return fmt.Errorf("clean manifest: %w", err)
		}
	case "help", "-help", "--help":
		fs.Usage()
		return nil
	default:
		fs.Usage()
		return fmt.Errorf("unknown command %s", cmd)
	}
	return nil
}

func (cfg *CmdManifestArgConfig) cmdUpsertFromUrl(args []string, hashes []string) error {
	if len(args) != 3 {
		return fmt.Errorf("usage: upsert-from-url <url> <filename> <manifestFileOrDir>")
	}

	url := args[0]
	filename := args[1]
	ebuildDirOrFile := args[2]

	entry, err := DownloadAndCreateManifestEntry(url, filename, hashes)
	if err != nil {
		return err
	}

	manifestPath := ebuildDirOrFile
	if _, file := filepath.Split(manifestPath); file != "Manifest" {
		manifestPath = filepath.Join(ebuildDirOrFile, "Manifest")
	}

	err = g2.UpsertManifest(manifestPath, entry)
	if err != nil {
		return fmt.Errorf("updating manifest: %w", err)
	}

	log.Printf("Done")
	return nil
}

func DownloadAndCreateManifestEntry(url, filename string, hashes []string) (*g2.ManifestEntry, error) {
	checksums, err := g2.DownloadAndChecksum(url, hashes)
	if err != nil {
		return nil, fmt.Errorf("downloading and calculating checksums for %s: %w", url, err)
	}

	entry := g2.NewManifestEntry("DIST", filename, checksums.Size)
	for _, h := range g2.AllHashes {
		if val, ok := checksums.Hashes[h]; ok && val != "" {
			entry.AddHash(h, val)
		}
	}
	return entry, nil
}

var atomicWriteManifest = g2.AtomicWriteManifest
var manifestFetcher g2.ManifestFetcher = g2.DefaultManifestFetcher{}

func resolveManifestHashesForTarget(target string, fallback []string) []string {
	dir := target
	if filepath.Base(target) == "Manifest" {
		dir = filepath.Dir(target)
	}
	currentDir, err := filepath.Abs(dir)
	if err != nil {
		return fallback
	}
	for {
		candidate := filepath.Join(currentDir, "metadata", "layout.conf")
		if _, err := os.Stat(candidate); err == nil {
			if lc, err := g2.ParseLayoutConf(candidate); err == nil {
				if manifestHashes := lc.GetValuesAsSlice("manifest-hashes"); len(manifestHashes) > 0 {
					return manifestHashes
				}
			}
			break
		}
		parent := filepath.Dir(currentDir)
		if parent == currentDir {
			break
		}
		currentDir = parent
	}
	return fallback
}

type manifestVerifyTargetReport struct {
	Target string                      `json:"target"`
	Status string                      `json:"status"`
	Check  g2.ManifestCheckLevel       `json:"check"`
	Result *g2.ManifestReconcileResult `json:"result,omitempty"`
	Error  string                      `json:"error,omitempty"`
}

func (cfg *CmdManifestArgConfig) cmdVerify(args []string, hashes []string) error {
	fs := flag.NewFlagSet("verify", flag.ExitOnError)
	check := fs.String("check", string(g2.ManifestCheckEntries), "Verification depth: entries or content")
	fix := fs.Bool("fix", false, "Force fix missing manifest entries (or repair content mismatches with --check=content)")
	clean := fs.Bool("clean", false, "Clean up unused manifest entries")
	format := fs.String("format", "text", "Output format: text or json")

	if err := fs.Parse(args); err != nil {
		return err
	}

	checkLevel, err := g2.ParseManifestCheckLevel(*check)
	if err != nil {
		return err
	}
	if *format != "text" && *format != "json" {
		return fmt.Errorf("invalid format %q (want text or json)", *format)
	}

	if fs.NArg() < 1 {
		return fmt.Errorf("usage: verify [--check entries|content] [--fix] [--clean] [--format text|json] <manifestFileOrDir> [<manifestFileOrDir>...]")
	}

	verifyMode := g2.VerifyContentNone
	if checkLevel == g2.ManifestCheckContent {
		verifyMode = g2.VerifyContentAll
	}

	var reports []manifestVerifyTargetReport
	var errs []string

	for _, target := range fs.Args() {
		var manifestPath, directory string
		info, err := os.Stat(target)
		if err != nil {
			msg := fmt.Sprintf("stat target %s: %v", target, err)
			errs = append(errs, msg)
			reports = append(reports, manifestVerifyTargetReport{
				Target: target,
				Status: "error",
				Check:  checkLevel,
				Error:  msg,
			})
			continue
		}

		if info.IsDir() {
			directory = target
			manifestPath = filepath.Join(target, "Manifest")
		} else {
			manifestPath = target
			directory = filepath.Dir(target)
		}

		log.Printf("Processing directory: %s (check=%s)", directory, checkLevel)

		manifest, err := g2.ParseManifest(manifestPath)
		if err != nil {
			msg := fmt.Sprintf("reading manifest %s: %v", manifestPath, err)
			errs = append(errs, msg)
			reports = append(reports, manifestVerifyTargetReport{
				Target: target,
				Status: "error",
				Check:  checkLevel,
				Error:  msg,
			})
			continue
		}

		targetHashes := resolveManifestHashesForTarget(target, hashes)
		res, recErr := g2.ReconcileManifest(g2.ReconcileManifestOptions{
			FS:               os.DirFS(directory),
			Dir:              ".",
			ExistingManifest: manifest,
			Hashes:           targetHashes,
			VerifyContent:    verifyMode,
			Fix:              *fix,
			Clean:            *clean,
			Fetcher:          manifestFetcher,
		})

		if res != nil {
			for _, u := range res.UncertainEbuilds {
				log.Printf("  Uncertain %s: sources incomplete or not authoritative", u)
			}
			for _, m := range res.Missing {
				log.Printf("    MISSING in manifest: %s (URL: %s)", m.Filename, m.URL)
			}
			for _, e := range res.Extra {
				log.Printf("    EXTRA in manifest: %s", e)
			}
			for _, v := range res.ValidationIssues {
				log.Printf("    INVALID in manifest: %s", v.Message)
			}
			for _, c := range res.Conflicts {
				log.Printf("    CONFLICT in manifest: %s", c.Message)
			}
			for _, mm := range res.ContentMismatches {
				log.Printf("    MISMATCH in manifest: %s", mm.Message)
			}
		}

		if recErr != nil {
			errs = append(errs, recErr.Error())
			reports = append(reports, manifestVerifyTargetReport{
				Target: target,
				Status: "error",
				Check:  checkLevel,
				Result: res,
				Error:  recErr.Error(),
			})
			continue
		}

		if res.Modified {
			if err := atomicWriteManifest(manifestPath, res.Manifest); err != nil {
				msg := fmt.Sprintf("writing manifest %s: %v", manifestPath, err)
				errs = append(errs, msg)
				reports = append(reports, manifestVerifyTargetReport{
					Target: target,
					Status: "error",
					Check:  checkLevel,
					Result: res,
					Error:  msg,
				})
				continue
			}
		}

		status := "verified"
		if res.Modified {
			status = "updated"
		}
		reports = append(reports, manifestVerifyTargetReport{
			Target: target,
			Status: status,
			Check:  checkLevel,
			Result: res,
		})
	}

	if *format == "json" {
		b, err := json.MarshalIndent(reports, "", "  ")
		if err != nil {
			return fmt.Errorf("marshaling verify output: %w", err)
		}
		fmt.Println(string(b))
	}

	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}

	return nil
}

func (cfg *CmdManifestArgConfig) cmdClean(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: clean <manifestFileOrDir>")
	}
	target := args[0]

	// Determine manifest path and directory
	var manifestPath, directory string
	info, err := os.Stat(target)
	if err != nil {
		return fmt.Errorf("stat target: %w", err)
	}

	if info.IsDir() {
		directory = target
		manifestPath = filepath.Join(target, "Manifest")
	} else {
		manifestPath = target
		directory = filepath.Dir(target)
	}

	log.Printf("Processing directory: %s", directory)

	return cleanPackageManifest(os.DirFS(directory), filepath.Base(manifestPath), func(data []byte) error {
		return os.WriteFile(manifestPath, data, 0644)
	})
}

func cleanPackageManifest(dirFS fs.FS, manifestName string, writeManifest func([]byte) error) error {
	// Repository-level Manifests are not package Manifests.
	if _, err := fs.Stat(dirFS, "profiles/repo_name"); err == nil {
		return fmt.Errorf("manifest clean requires a package directory, not a repository root")
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("checking repository root: %w", err)
	}

	entries, err := fs.ReadDir(dirFS, ".")
	if err != nil {
		return fmt.Errorf("reading package directory: %w", err)
	}
	hasEbuild := false
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".ebuild") {
			hasEbuild = true
			break
		}
	}
	if !hasEbuild {
		return fmt.Errorf("manifest clean requires a package directory containing an ebuild")
	}

	manifest := &g2.Manifest{}
	content, err := fs.ReadFile(dirFS, manifestName)
	if err == nil {
		manifest, err = g2.ParseManifestContent(string(content))
	} else if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if err != nil {
		return fmt.Errorf("reading manifest: %w", err)
	}
	if err := g2.CleanManifest(dirFS, ".", manifest); err != nil {
		return fmt.Errorf("cleaning manifest: %w", err)
	}
	return writeManifest([]byte(manifest.String()))
}
