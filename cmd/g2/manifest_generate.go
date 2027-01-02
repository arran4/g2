package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"github.com/arran4/g2"
)

// manifestSource separates URL naming from fetching; never uses Content-Disposition.
func manifestSource(source string) (*url.URL, string, error) {
	if !strings.Contains(source, "://") {
		return nil, filepath.Base(source), nil
	}
	u, err := url.Parse(source)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.Fragment != "" {
		return nil, "", fmt.Errorf("source must be a local path or HTTP(S) URL without credentials or fragment")
	}
	return u, path.Base(u.Path), nil
}

func validManifestName(name, kind string) bool {
	if name == "" || name == "." || name == ".." || strings.ContainsRune(name, '\\') || strings.HasPrefix(name, "/") || path.Clean(name) != name || strings.HasPrefix(name, "../") {
		return false
	}
	if kind != "AUX" && strings.ContainsRune(name, '/') {
		return false
	}
	return strings.IndexFunc(name, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) < 0
}

func openManifestSource(ctx context.Context, client *http.Client, src string) (io.ReadCloser, error) {
	u, _, err := manifestSource(src)
	if err != nil {
		return nil, err
	}
	if u == nil {
		before, err := os.Stat(src)
		if err != nil {
			return nil, err
		}
		if !before.Mode().IsRegular() {
			return nil, fmt.Errorf("source must be a regular file")
		}
		f, err := os.Open(src)
		if err != nil {
			return nil, err
		}
		info, err := f.Stat()
		if err != nil {
			return nil, errors.Join(err, f.Close())
		}
		if !info.Mode().IsRegular() {
			return nil, errors.Join(fmt.Errorf("source must be a regular file"), f.Close())
		}
		return f, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK || (resp.Header.Get("Content-Encoding") != "" && resp.Header.Get("Content-Encoding") != "identity") {
		return nil, errors.Join(fmt.Errorf("expected HTTP 200 and unencoded artifact; got %s", resp.Status), resp.Body.Close())
	}
	return resp.Body, nil
}

func manifestGeneratedEntry(ctx context.Context, client *http.Client, source, name, kind string, hashes []string) (*g2.ManifestEntry, error) {
	if !validManifestName(name, kind) {
		return nil, fmt.Errorf("invalid Manifest filename %q", name)
	}
	r, err := openManifestSource(ctx, client, source)
	if err != nil {
		return nil, err
	}
	cs, err := g2.ChecksumReader(r, hashes)
	closeErr := r.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	e := g2.NewManifestEntry(kind, name, cs.Size)
	for _, h := range g2.AllHashes {
		if digest, ok := cs.Hashes[h]; ok {
			e.AddHash(h, digest)
		}
	}
	return e, nil
}

func (cfg *CmdManifestArgConfig) cmdManifestGenerate(args, hashes []string, stdout io.Writer, client *http.Client) error {
	flags := flag.NewFlagSet("generate", flag.ContinueOnError)
	kind := flags.String("type", "", "Entry type: AUX, DIST, EBUILD, MISC (omit for a type-free single-file record)")
	name := flags.String("name", "", "Filename to record instead of source basename")
	output := flags.String("output", "-", "Output file (default stdout); replace atomically")
	ebuild := flags.Bool("ebuild", false, "Generate DIST records for a statically resolvable local or HTTP(S) ebuild")
	srcURI := flags.Bool("src-uri", false, "Generate DIST records from a quoted, already-expanded SRC_URI list")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 1 || (*ebuild && *srcURI) {
		return fmt.Errorf("usage: generate [--type TYPE] [--name FILENAME] [--output PATH] SOURCE; or generate [--output PATH] --ebuild EBUILD; or generate [--output PATH] --src-uri 'SRC_URI'")
	}
	if len(hashes) == 0 {
		return fmt.Errorf("at least one Manifest hash is required")
	}
	source := flags.Arg(0)
	entryType := strings.ToUpper(*kind)
	switch entryType {
	case "", "AUX", "DIST", "EBUILD", "MISC":
	default:
		return fmt.Errorf("unknown Manifest type %q", *kind)
	}
	ctx := context.Background()
	m := &g2.Manifest{}
	if !*ebuild && !*srcURI {
		_, filename, err := manifestSource(source)
		if err != nil {
			return err
		}
		if *name != "" {
			filename = *name
		}
		entry, err := manifestGeneratedEntry(ctx, client, source, filename, entryType, hashes)
		if err != nil {
			return fmt.Errorf("generating record: %w", err)
		}
		m.Entries = append(m.Entries, entry)
	} else {
		if entryType != "" || *name != "" {
			return fmt.Errorf("--type and --name only apply to single-file mode")
		}
		var uris []g2.URIEntry
		if *ebuild {
			_, filename, err := manifestSource(source)
			if err != nil {
				return err
			}
			if !strings.HasSuffix(filename, ".ebuild") || len(g2.ParseEbuildVariables(filename)) == 0 {
				return fmt.Errorf("source must have a versioned .ebuild filename")
			}
			r, err := openManifestSource(ctx, client, source)
			if err != nil {
				return err
			}
			const limit = 2 << 20
			content, err := io.ReadAll(io.LimitReader(r, limit+1))
			closeErr := r.Close()
			if err != nil {
				return err
			}
			if closeErr != nil {
				return closeErr
			}
			if len(content) > limit {
				return fmt.Errorf("ebuild exceeds 2 MiB")
			}
			e, err := g2.ParseEbuildContent(filename, content, g2.ParseFull)
			if err != nil {
				return err
			}
			if !e.IsSrcUriAuthoritative() {
				return fmt.Errorf("ebuild SRC_URI is not statically authoritative; supply an expanded --src-uri list")
			}
			uris = e.SrcUri
		} else {
			var uncertain bool
			uris, uncertain = g2.ParseSrcURI(source)
			if uncertain {
				return fmt.Errorf("invalid or unresolved SRC_URI")
			}
		}
		// Validate all sources before downloading; refuse ambiguous names instead of guessing mirror identity.
		names := make(map[string]string)
		for _, uri := range uris {
			if strings.ContainsAny(uri.URL, "$`") || strings.ContainsAny(uri.Filename, "$`") {
				return fmt.Errorf("unresolved SRC_URI variable")
			}
			u, basename, err := manifestSource(uri.URL)
			if err != nil || u == nil {
				return fmt.Errorf("SRC_URI supports HTTP(S) only")
			}
			filename := uri.Filename
			if filename == filepath.Base(uri.URL) {
				filename = basename
			}
			if !validManifestName(filename, "DIST") {
				return fmt.Errorf("invalid DIST filename %q", filename)
			}
			if prior, ok := names[filename]; ok && prior != uri.URL {
				return fmt.Errorf("ambiguous sources for %q; supply an explicit resolved list", filename)
			}
			names[filename] = uri.URL
		}
		filenames := make([]string, 0, len(names))
		for filename := range names {
			filenames = append(filenames, filename)
		}
		sort.Strings(filenames)
		for _, filename := range filenames {
			uri := names[filename]
			entry, err := manifestGeneratedEntry(ctx, client, uri, filename, "DIST", hashes)
			if err != nil {
				return fmt.Errorf("generating DIST %q: %w", filename, err)
			}
			m.Entries = append(m.Entries, entry)
		}
		m.Sort()
	}
	if *output == "-" {
		_, err := io.WriteString(stdout, m.String())
		return err
	}
	return g2.AtomicWriteManifest(*output, m)
}
