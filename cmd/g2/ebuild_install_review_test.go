package main

import (
	"encoding/json"
	"fmt"
	"github.com/go-git/go-git/v5/plumbing/transport"
	gitClient "github.com/go-git/go-git/v5/plumbing/transport/client"
	gitHTTP "github.com/go-git/go-git/v5/plumbing/transport/http"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arran4/g2"
)

type fixtureInstallReview struct {
	t               *testing.T
	bare            string
	created, opened int
	advanceBase     bool
	failOpen        bool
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
	p.created++
	gitInstallTest(p.t, p.bare, "branch", branch, sha)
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
			gitOpts := installGitOptions{mode: "pr", remote: "origin", dryRun: tc.dry, review: provider, reviewBranch: "review/demo"}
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
