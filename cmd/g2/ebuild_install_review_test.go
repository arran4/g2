package main

import (
	"encoding/json"
	"encoding/pem"
	"fmt"
	"github.com/go-git/go-git/v5/plumbing/transport"
	gitClient "github.com/go-git/go-git/v5/plumbing/transport/client"
	gitHTTP "github.com/go-git/go-git/v5/plumbing/transport/http"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/arran4/g2"
)

type fixtureInstallReview struct {
	t               *testing.T
	bare            string
	created, opened int
	advanceBase     bool
	failOpen        bool
	branchMutation  func(branch string)
}

func (p *fixtureInstallReview) CreateBranch(branch, sha string) error {
	if p.advanceBase {
		// A competing writer moves the primary branch before guarded push.
		other := filepath.Join(p.t.TempDir(), "other")
		gitInstallTest(p.t, filepath.Dir(other), "clone", p.bare, other)
		gitInstallTest(p.t, other, "config", "user.name", "Other Writer")
		gitInstallTest(p.t, other, "config", "user.email", "other@example.org")
		installFixtureFile(p.t, filepath.Join(other, "README"), "new commit")
		gitInstallTest(p.t, other, "add", "README")
		gitInstallTest(p.t, other, "commit", "-m", "advance")
		gitInstallTest(p.t, other, "push", "origin", "trunk")
	}
	if gitInstallTest(p.t, p.bare, "for-each-ref", "--format=%(refname)", "refs/heads/"+branch) != "" {
		return fmt.Errorf("review branch already exists")
	}
	p.created++
	gitInstallTest(p.t, p.bare, "branch", branch, sha)
	if p.branchMutation != nil {
		p.branchMutation(branch)
	}
	return nil
}

func (p *fixtureInstallReview) OpenReview(branch, base, title string) (string, error) {
	p.opened++
	if base != "trunk" || title == "" || branch != "review/demo" {
		p.t.Fatalf("unexpected review: %s %s %s", branch, base, title)
	}
	if p.failOpen {
		return "", fmt.Errorf("fixture review failed")
	}
	return "https://example.org/group/repo/merge_requests/1", nil
}

func TestInstallRemoteReviewTransaction(t *testing.T) {
	for _, backend := range []string{"go-git", "git"} {
		t.Run(backend, func(t *testing.T) {
			for _, tc := range []struct {
				name               string
				dry, race, failure bool
			}{
				{name: "success"}, {name: "dry-run", dry: true}, {name: "concurrent-base", race: true}, {name: "review-api-failure", failure: true},
			} {
				t.Run(tc.name, func(t *testing.T) {
					checkout, bare := gitInstallCheckout(t)
					installRemoteTestIdentity(t)
					before := gitInstallTest(t, bare, "rev-parse", "trunk")
					provider := &fixtureInstallReview{t: t, bare: bare, advanceBase: tc.race, failOpen: tc.failure}
					opts := g2.InstallEbuildOptions{Atom: "app-misc/demo", CandidateFilename: "demo-1.ebuild", CandidateContent: []byte(transferEbuild), CacheMode: g2.InstallCacheNone, DryRun: tc.dry}
					gitOpts := installGitOptions{mode: "pr", remote: "origin", dryRun: tc.dry, review: provider, reviewBranch: "review/demo", backend: backend, nativeRemote: backend == "git"}
					_, state, err := installRemoteDestination(bare, opts, gitOpts)
					if tc.dry {
						if err != nil || provider.created != 0 || provider.opened != 0 || state.State != "dry-run" {
							t.Fatalf("dry-run wrote: %+v %v", state, err)
						}
						return
					}
					if provider.created != 1 {
						t.Fatalf("expected one branch, got %d", provider.created)
					}
					if tc.race {
						if err == nil || provider.opened != 0 || gitInstallTest(t, bare, "rev-parse", "review/demo") != before || state.State != "review-branch-created" {
							t.Fatalf("concurrent base was not guarded: %+v %v", state, err)
						}
						return
					}
					if provider.opened != 1 || gitInstallTest(t, bare, "rev-parse", "trunk") != before {
						t.Fatal("primary branch changed or review not opened")
					}
					if got := gitInstallTest(t, bare, "diff", "--name-only", before, "review/demo"); got != "app-misc/demo/demo-1.ebuild" {
						t.Fatalf("unexpected changes: %s", got)
					}
					if tc.failure {
						if err == nil || state.State != "review-branch-pushed" || state.ReviewBranch != "review/demo" {
							t.Fatalf("partial publication not reported: %+v %v", state, err)
						}
					} else if err != nil || state.State != "review-opened" || state.ReviewURL == "" {
						t.Fatalf("review failed: %+v %v", state, err)
					}
					if _, err := os.Stat(filepath.Join(checkout, "app-misc")); !os.IsNotExist(err) {
						t.Fatal("existing local checkout modified")
					}
				})
			}
		})
	}
}

func TestInstallHostedReviewAPIs(t *testing.T) {
	for _, kind := range []string{"github", "gitlab"} {
		t.Run(kind, func(t *testing.T) {
			const token = "fixture-token"
			const sha = "1234567890abcdef1234567890abcdef12345678"
			var calls int
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.Method != "POST" {
					t.Error("expected POST")
				}
				var body map[string]string
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if kind == "github" && r.Header.Get("Authorization") != "Bearer "+token || kind == "gitlab" && r.Header.Get("PRIVATE-TOKEN") != token {
					t.Error("missing auth")
				}
				w.WriteHeader(http.StatusCreated)
				switch {
				case kind == "github" && r.URL.Path == "/git/refs":
					if body["ref"] != "refs/heads/review/demo" || body["sha"] != sha {
						t.Error(body)
					}
					_, _ = fmt.Fprintf(w, `{"ref":"refs/heads/review/demo","object":{"sha":%q}}`, sha)
				case kind == "github" && r.URL.Path == "/pulls":
					if body["head"] != "review/demo" || body["base"] != "trunk" {
						t.Error(body)
					}
					_, _ = fmt.Fprint(w, `{"html_url":"https://example.org/repo/pull/1"}`)
				case kind == "gitlab" && r.URL.Path == "/repository/branches":
					if body["branch"] != "review/demo" || body["ref"] != sha {
						t.Error(body)
					}
					_, _ = fmt.Fprintf(w, `{"name":"review/demo","commit":{"id":%q}}`, sha)
				case kind == "gitlab" && r.URL.Path == "/merge_requests":
					if body["source_branch"] != "review/demo" || body["target_branch"] != "trunk" {
						t.Error(body)
					}
					_, _ = fmt.Fprint(w, `{"web_url":"https://example.org/repo/merge_requests/1"}`)
				default:
					t.Error("unexpected path", r.URL.Path)
				}
			}))
			defer server.Close()
			p := &installHostedReview{provider: kind, api: server.URL, token: token, reviewHost: "example.org", client: server.Client()}
			if err := p.CreateBranch("review/demo", sha); err != nil {
				t.Fatal(err)
			}
			if _, err := p.OpenReview("review/demo", "trunk", "Install demo"); err != nil {
				t.Fatal(err)
			}
			if calls != 2 {
				t.Fatal(calls)
			}
		})
	}
}

func TestInstallReviewCredentialAndBranchRules(t *testing.T) {
	if _, err := newInstallHostedReview("https://example.org/team/repo.git", "", "token"); err == nil {
		t.Fatal("unknown host unexpectedly inferred")
	}
	if _, err := newInstallHostedReview("https://github.com/team/repo.git", "", ""); err == nil {
		t.Fatal("credential-free review accepted")
	}
	p, err := newInstallHostedReview("https://git.example.org/team/sub/repo.git", "gitlab", "token")
	if err != nil || !strings.HasSuffix(p.api, "team%2Fsub%2Frepo") {
		t.Fatalf("nested GitLab path failed: %+v %v", p, err)
	}
	if _, err := installHTTPSAuth("ssh://git@example.org/repo", "", "secret"); err == nil {
		t.Fatal("token over non-HTTPS accepted")
	}
	if _, err := installReviewBranch("trunk", "refs/heads/trunk", "", ""); err == nil {
		t.Fatal("review targeting primary branch accepted")
	}
}

func TestInstallCredentialTransport(t *testing.T) {
	raw := "https://example.org/group/repo.git"
	auth, err := installHTTPSAuth(raw, "oauth2", "fixture-token")
	if err != nil {
		t.Fatal(err)
	}
	internal := installAuthenticatedURL(raw, auth)
	parsed, err := url.Parse(internal)
	if err != nil || parsed.Scheme != installAuthScheme || parsed.Host != "example.org" || parsed.User != nil {
		t.Fatalf("bad scoped internal URL %q %v", internal, err)
	}
	endpoint, err := transport.NewEndpoint(internal)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := gitClient.NewClient(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := tr.(installAuthTransport); !ok {
		t.Fatal("credential-bearing clone did not use no-redirect transport")
	}
}

func TestInstallCredentialTransportRefusesRedirect(t *testing.T) {
	seen := 0
	destination := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen++
		t.Error("credential-bearing Git request followed redirect")
	}))
	defer destination.Close()
	original := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, token, ok := r.BasicAuth()
		if !ok || user != "oauth2" || token != "fixture-token" {
			t.Error("expected fixture authentication")
		}
		http.Redirect(w, r, destination.URL+"/repo/info/refs", http.StatusFound)
	}))
	defer original.Close()
	raw := original.URL + "/repo.git"
	auth, err := installHTTPSAuth(raw, "oauth2", "fixture-token")
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := transport.NewEndpoint(installAuthenticatedURL(raw, auth))
	if err != nil {
		t.Fatal(err)
	}
	// Same production transport, injected only with the fixture TLS client.
	tr := installAuthTransport{gitHTTP.NewClientWithOptions(original.Client(), &gitHTTP.ClientOptions{RedirectPolicy: gitHTTP.NoFollowRedirects})}
	sess, err := tr.NewUploadPackSession(endpoint, auth)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sess.Close() }()
	if _, err := sess.AdvertisedReferences(); err == nil || seen != 0 {
		t.Fatalf("redirect accepted: %v calls=%d", err, seen)
	}
}

func TestNativeReviewRefRaces(t *testing.T) {
	for _, race := range []string{"delete", "rewind", "advance", "collision"} {
		t.Run(race, func(t *testing.T) {
			checkout, bare := gitInstallCheckout(t)
			installRemoteTestIdentity(t)
			older := gitInstallTest(t, checkout, "rev-parse", "HEAD")
			installFixtureFile(t, filepath.Join(checkout, "README"), "new base")
			gitInstallTest(t, checkout, "commit", "-am", "advance base")
			gitInstallTest(t, checkout, "push", "origin", "trunk")
			base := gitInstallTest(t, checkout, "rev-parse", "HEAD")
			gitInstallTest(t, checkout, "checkout", "-b", "competing")
			installFixtureFile(t, filepath.Join(checkout, "README"), "competing commit")
			gitInstallTest(t, checkout, "commit", "-am", "other writer")
			gitInstallTest(t, checkout, "push", "origin", "competing")
			other := gitInstallTest(t, checkout, "rev-parse", "HEAD")
			want := base
			provider := &fixtureInstallReview{t: t, bare: bare}
			if race == "collision" {
				gitInstallTest(t, bare, "branch", "review/demo", base)
			} else {
				provider.branchMutation = func(branch string) {
					ref := "refs/heads/" + branch
					switch race {
					case "delete":
						gitInstallTest(t, bare, "update-ref", "-d", ref, base)
						want = ""
					case "rewind":
						gitInstallTest(t, bare, "update-ref", ref, older, base)
						want = older
					case "advance":
						gitInstallTest(t, bare, "update-ref", ref, other, base)
						want = other
					}
				}
			}
			opts := g2.InstallEbuildOptions{Atom: "app-misc/demo", CandidateFilename: "demo-1.ebuild", CandidateContent: []byte(transferEbuild), CacheMode: g2.InstallCacheNone}
			_, state, err := installRemoteDestination(bare, opts, installGitOptions{mode: "pr", backend: "git", nativeRemote: true, remote: "origin", review: provider, reviewBranch: "review/demo"})
			wantState := "review-branch-created"
			if race == "collision" {
				wantState = "review-branch-pending"
			}
			if err == nil || state.State != wantState || provider.opened != 0 {
				t.Fatalf("race was not guarded: %+v %v", state, err)
			}
			if got := gitInstallTest(t, bare, "for-each-ref", "--format=%(objectname)", "refs/heads/review/demo"); got != want {
				t.Fatalf("competing ref overwritten: got %q want %q", got, want)
			}
			if got := gitInstallTest(t, bare, "rev-parse", "trunk"); got != base {
				t.Fatal("primary branch changed")
			}
		})
	}
}

func TestNativeReviewNoopAndStaleBeforeCreation(t *testing.T) {
	for _, scenario := range []string{"noop", "stale"} {
		t.Run(scenario, func(t *testing.T) {
			checkout, bare := gitInstallCheckout(t)
			installRemoteTestIdentity(t)
			opts := g2.InstallEbuildOptions{Atom: "app-misc/demo", CandidateFilename: "demo-1.ebuild", CandidateContent: []byte(transferEbuild), CacheMode: g2.InstallCacheNone}
			if scenario == "noop" {
				if _, _, err := installRemoteDestination(bare, opts, installGitOptions{mode: "push", backend: "git", nativeRemote: true, remote: "origin"}); err != nil {
					t.Fatal(err)
				}
			} else {
				opts.BeforeApply = func(string, string, []g2.PlannedMutation) error {
					installFixtureFile(t, filepath.Join(checkout, "README"), "competing change")
					gitInstallTest(t, checkout, "commit", "-am", "advance")
					gitInstallTest(t, checkout, "push", "origin", "trunk")
					return nil
				}
			}
			p := &fixtureInstallReview{t: t, bare: bare}
			_, state, err := installRemoteDestination(bare, opts, installGitOptions{mode: "pr", backend: "git", nativeRemote: true, remote: "origin", review: p, reviewBranch: "review/demo"})
			if p.created != 0 || p.opened != 0 || gitInstallTest(t, bare, "for-each-ref", "--format=%(refname)", "refs/heads/review/demo") != "" {
				t.Fatal("review API was written on no-op or stale branch")
			}
			if scenario == "noop" && (err != nil || state.State != "unchanged") || scenario == "stale" && (err == nil || state.State != "review-branch-pending") {
				t.Fatalf("unexpected result %+v %v", state, err)
			}
		})
	}
}

func TestNativeReviewRejectsRewrittenRepository(t *testing.T) {
	_, declared := gitInstallCheckout(t)
	_, different := gitInstallCheckout(t)
	installRemoteTestIdentity(t)
	// Native Git can use configured URL rewriting for transport, but the
	// API repository must still identify the same remote.
	gitInstallTest(t, different, "rev-parse", "HEAD")
	global := filepath.Join(t.TempDir(), "gitconfig")
	installFixtureFile(t, global, fmt.Sprintf("[user]\n name = Review Test\n email = test@example.org\n[url %q]\n insteadOf = %s\n", different, declared))
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	p := &fixtureInstallReview{t: t, bare: declared}
	opts := g2.InstallEbuildOptions{Atom: "app-misc/demo", CandidateFilename: "demo-1.ebuild", CandidateContent: []byte(transferEbuild), CacheMode: g2.InstallCacheNone}
	_, _, err := installRemoteDestination(declared, opts, installGitOptions{mode: "pr", backend: "git", nativeRemote: true, remote: "origin", review: p, reviewBranch: "review/demo"})
	if err == nil || !strings.Contains(err.Error(), "does not identify") || p.created != 0 || p.opened != 0 {
		t.Fatalf("unrelated repository was accepted: %v", err)
	}
}

func TestNativeReviewDetectsRefMutationAfterPush(t *testing.T) {
	for _, ref := range []string{"refs/heads/trunk", "refs/heads/review/demo"} {
		t.Run(ref, func(t *testing.T) {
			_, bare := gitInstallCheckout(t)
			installRemoteTestIdentity(t)
			cloned, err := cloneNativeInstallTarget(bare, "")
			if err != nil {
				t.Fatal(err)
			}
			defer cloned.close()
			p := &fixtureInstallReview{t: t, bare: bare}
			tx, err := openInstallGitTransaction(cloned.root, installGitOptions{mode: "pr", backend: "git", nativeRemote: true, remote: "origin", review: p, reviewURL: bare, reviewBranch: "review/demo"})
			if err != nil {
				t.Fatal(err)
			}
			g := tx.git.(*nativeInstallGit)
			run := g.runner
			g.runner = func(root string, args ...string) ([]byte, error) {
				out, err := run(root, args...)
				if err == nil && len(args) > 4 && args[0] == "-c" && args[4] == "push" {
					gitInstallTest(t, bare, "update-ref", "-d", ref)
				}
				return out, err
			}
			opts := g2.InstallEbuildOptions{RepoDir: cloned.root, Atom: "app-misc/demo", CandidateFilename: "demo-1.ebuild", CandidateContent: []byte(transferEbuild), CacheMode: g2.InstallCacheNone, BeforeApply: tx.BeforeApply}
			res, err := g2.InstallEbuild(opts)
			if err != nil {
				t.Fatal(err)
			}
			err = tx.finish(res)
			if err == nil || tx.result.State != "review-branch-pushed" || p.opened != 0 {
				t.Fatalf("post-push race not detected: %+v %v", tx.result, err)
			}
		})
	}
}

func TestNativeHostedReviewUsesProviderAPIs(t *testing.T) {
	for _, kind := range []string{"github", "gitlab"} {
		t.Run(kind, func(t *testing.T) {
			_, bare := gitInstallCheckout(t)
			installRemoteTestIdentity(t)
			base := gitInstallTest(t, bare, "rev-parse", "trunk")
			const token = "fixture-api-token"
			var calls int
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				var body map[string]string
				if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&body) != nil {
					t.Error("invalid request")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if kind == "github" && r.Header.Get("Authorization") != "Bearer "+token || kind == "gitlab" && r.Header.Get("PRIVATE-TOKEN") != token {
					t.Error("invalid authorization")
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				switch {
				case kind == "github" && r.URL.Path == "/git/refs" || kind == "gitlab" && r.URL.Path == "/repository/branches":
					if kind == "github" && (body["ref"] != "refs/heads/review/demo" || body["sha"] != base) || kind == "gitlab" && (body["branch"] != "review/demo" || body["ref"] != base) {
						t.Error("invalid branch request")
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					cmd := exec.Command("git", "-C", bare, "update-ref", "refs/heads/review/demo", base, strings.Repeat("0", 40))
					if out, err := cmd.CombinedOutput(); err != nil {
						t.Errorf("create branch fixture: %s %v", out, err)
						w.WriteHeader(http.StatusConflict)
						return
					}
					w.WriteHeader(http.StatusCreated)
					if kind == "github" {
						_, _ = fmt.Fprintf(w, `{"ref":"refs/heads/review/demo","object":{"sha":%q}}`, base)
					} else {
						_, _ = fmt.Fprintf(w, `{"name":"review/demo","commit":{"id":%q}}`, base)
					}
				case kind == "github" && r.URL.Path == "/pulls" || kind == "gitlab" && r.URL.Path == "/merge_requests":
					if kind == "github" && (body["head"] != "review/demo" || body["base"] != "trunk") || kind == "gitlab" && (body["source_branch"] != "review/demo" || body["target_branch"] != "trunk") {
						t.Error("invalid review request")
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					// The provider receives the review request only after native
					// Git published the exact scoped package commit.
					out, err := exec.Command("git", "-C", bare, "diff", "--name-only", base, "review/demo").Output()
					if err != nil || strings.TrimSpace(string(out)) != "app-misc/demo/demo-1.ebuild" {
						t.Errorf("wrong review diff %q %v", out, err)
						w.WriteHeader(http.StatusConflict)
						return
					}
					w.WriteHeader(http.StatusCreated)
					if kind == "github" {
						_, _ = fmt.Fprint(w, `{"html_url":"https://example.org/repo/pull/1"}`)
					} else {
						_, _ = fmt.Fprint(w, `{"web_url":"https://example.org/repo/merge_requests/1"}`)
					}
				default:
					t.Error("unexpected request path", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()
			p := &installHostedReview{provider: kind, api: server.URL, token: token, reviewHost: "example.org", client: server.Client()}
			opts := g2.InstallEbuildOptions{Atom: "app-misc/demo", CandidateFilename: "demo-1.ebuild", CandidateContent: []byte(transferEbuild), CacheMode: g2.InstallCacheNone}
			_, state, err := installRemoteDestination(bare, opts, installGitOptions{mode: "pr", backend: "git", nativeRemote: true, remote: "origin", review: p, reviewBranch: "review/demo"})
			if err != nil || state.State != "review-opened" || calls != 2 || state.ReviewURL == "" {
				t.Fatalf("review failed: %+v %v, calls %d", state, err, calls)
			}
			if got := gitInstallTest(t, bare, "rev-parse", "trunk"); got != base {
				t.Fatal("primary changed")
			}
		})
	}
}

func TestNativeReviewRedirectAndEndpointPolicy(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("native Git required")
	}
	raw := "https://example.org/group/repo.git"
	root := t.TempDir()
	global := filepath.Join(root, "gitconfig")
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	installFixtureFile(t, global, "[http \"https://example.org/group/repo.git\"]\n followRedirects = true\n")
	run := nativeInstallSourceRunner(os.Environ())
	guarded, err := nativeInstallReviewRunner(root, raw, run)
	if err != nil {
		t.Fatal(err)
	}
	out, err := guarded(root, "config", "--get-urlmatch", "http.followRedirects", raw)
	if err != nil || strings.TrimSpace(string(out)) != "false" {
		t.Fatalf("redirect policy not enforced: %q %v", out, err)
	}
	installFixtureFile(t, global, "[url \"http://example.org/\"]\n insteadOf = https://example.org/\n")
	if _, err := nativeInstallReviewRunner(root, raw, run); err == nil {
		t.Fatal("HTTP downgrade accepted")
	}
	installFixtureFile(t, global, "[url \"ssh://git@example.org/\"]\n insteadOf = https://example.org/\n")
	if _, err := nativeInstallReviewRunner(root, raw, run); err != nil {
		t.Fatalf("same-repository SSH rewrite rejected: %v", err)
	}
}

func TestNativeReviewCLISelection(t *testing.T) {
	t.Setenv("G2_REVIEW_TEST_TOKEN", "fixture-api-only")
	cfg := &CmdEbuildArgConfig{MainArgConfig: &MainArgConfig{}}
	for _, args := range [][]string{
		{"--to", "git-cli:https://github.com/example/overlay.git", "--mode", "pr", "--to-token-env", "G2_REVIEW_TEST_TOKEN"},
		{"--to", "git-cli:https://gitlab.example.org/example/overlay.git", "--to-provider", "gitlab", "--to-token-env", "G2_REVIEW_TEST_TOKEN"},
	} {
		// Provider and token selection must succeed without attempting Git
		// or API operations; no candidate was supplied.
		if err := cfg.cmdEbuildInstall(args); err == nil || !strings.Contains(err.Error(), "usage: g2 ebuild install") {
			t.Fatalf("native review flags rejected or attempted install: %v", err)
		}
	}
	if err := cfg.cmdEbuildInstall([]string{"--to", "git-cli:https://github.com/example/overlay.git", "--mode", "pr"}); err == nil || !strings.Contains(err.Error(), "--to-token-env") {
		t.Fatalf("missing API token accepted: %v", err)
	}
}

func TestNativeReviewRefusesActualHTTPSRedirect(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("native Git required")
	}
	var entered, redirected atomic.Int32
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer other.Close()
	first := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entered.Add(1)
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound)
	}))
	defer first.Close()
	root := t.TempDir()
	raw := first.URL + "/repo.git"
	global := filepath.Join(root, "gitconfig")
	ca := filepath.Join(root, "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: first.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	installFixtureFile(t, global, fmt.Sprintf("[http %q]\n followRedirects = true\n", raw))
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_SSL_CAINFO", ca)
	t.Setenv("NO_PROXY", "127.0.0.1")
	run, err := nativeInstallReviewRunner(root, raw, nativeInstallSourceRunner(os.Environ()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := run(root, "ls-remote", "--", raw); err == nil {
		t.Fatal("redirect unexpectedly succeeded")
	}
	if entered.Load() == 0 || redirected.Load() != 0 {
		t.Fatalf("native redirect guard did not exercise HTTPS correctly: entry %d, redirected %d", entered.Load(), redirected.Load())
	}
}
