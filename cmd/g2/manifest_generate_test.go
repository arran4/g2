package main

import (
	"bytes"
	"crypto/sha512"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/arran4/g2"
)

func TestManifestGenerate(t *testing.T) {
	dir := t.TempDir()
	local := filepath.Join(dir, "local.bin")
	if err := os.WriteFile(local, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/demo-1.0.ebuild":
			if _, err := fmt.Fprintf(w, "EAPI=8\nSRC_URI=%q\n", "http://"+r.Host+"/download?token=x -> demo.tar.gz"); err != nil {
				t.Errorf("write fixture ebuild: %v", err)
			}
		case "/download":
			if _, err := fmt.Fprint(w, "abc"); err != nil {
				t.Errorf("write fixture body: %v", err)
			}
		case "/truncated":
			w.Header().Set("Content-Length", "8")
			if _, err := fmt.Fprint(w, "abc"); err != nil {
				t.Errorf("write fixture body: %v", err)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfg := &CmdManifestArgConfig{}
	digest := fmt.Sprintf("%x", sha512.Sum512([]byte("abc")))
	record := func(prefix, name string) string { return fmt.Sprintf("%s%s 3 SHA512 %s\n", prefix, name, digest) }
	tests := []struct {
		name string
		args []string
		want string
		fail bool
	}{
		{"local no type", []string{local}, record("", "local.bin"), false},
		{"local type", []string{"--type", "aux", "--name", "sub/local.bin", local}, record("AUX ", "sub/local.bin"), false},
		{"remote type", []string{"--type", "DIST", srv.URL + "/download?x=1"}, record("DIST ", "download"), false},
		{"remote ebuild rename", []string{"--ebuild", srv.URL + "/demo-1.0.ebuild"}, record("DIST ", "demo.tar.gz"), false},
		{"expanded uri", []string{"--src-uri", srv.URL + "/download -> z " + srv.URL + "/download -> a"}, record("DIST ", "a") + record("DIST ", "z"), false},
		{"invalid type", []string{"--type", "nope", local}, "", true},
		{"invalid basename", []string{"--name", "../escape", local}, "", true},
		{"invalid scheme", []string{"file:///etc/passwd"}, "", true},
		{"ambiguous", []string{"--src-uri", srv.URL + "/download -> same " + srv.URL + "/missing -> same"}, "", true},
		{"partial network", []string{"--src-uri", srv.URL + "/download " + srv.URL + "/truncated"}, "", true},
		{"remote missing", []string{srv.URL + "/missing"}, "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			err := cfg.cmdManifestGenerate(tc.args, []string{g2.HashSha512}, &out, srv.Client())
			if (err != nil) != tc.fail || out.String() != tc.want {
				t.Fatalf("err=%v\n got %q\nwant %q", err, out.String(), tc.want)
			}
		})
	}
	target := filepath.Join(dir, "Manifest")
	var out bytes.Buffer
	if err := cfg.cmdManifestGenerate([]string{"--type", "DIST", "--output", target, local}, []string{g2.HashSha512}, &out, srv.Client()); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != record("DIST ", "local.bin") || out.Len() != 0 {
		t.Fatalf("got %q, %v, stdout=%q", got, err, out.String())
	}
	if err := cfg.cmdManifestGenerate([]string{"--output", target, srv.URL + "/truncated"}, []string{g2.HashSha512}, &out, srv.Client()); err == nil {
		t.Fatal("expected truncated download failure")
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != record("DIST ", "local.bin") {
		t.Fatalf("failure altered output: %q %v", got, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Fatalf("unexpected saved files: %v %v", entries, err)
	}
}
