package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/transport"
	gitClient "github.com/go-git/go-git/v5/plumbing/transport/client"
	gitHTTP "github.com/go-git/go-git/v5/plumbing/transport/http"
)

// go-git dispatches transports by URL scheme. Install a private scheme once
// for credential-bearing temporary clones, leaving its normal HTTP/HTTPS
// transport untouched. The private transport refuses redirects, ensuring
// caller-selected credentials never move to another endpoint.
const installAuthScheme = "g2-install-https"

type installAuthTransport struct{ transport.Transport }

func (t installAuthTransport) NewUploadPackSession(ep *transport.Endpoint, auth transport.AuthMethod) (transport.UploadPackSession, error) {
	copy := *ep
	copy.Protocol = "https"
	return t.Transport.NewUploadPackSession(&copy, auth)
}
func (t installAuthTransport) NewReceivePackSession(ep *transport.Endpoint, auth transport.AuthMethod) (transport.ReceivePackSession, error) {
	copy := *ep
	copy.Protocol = "https"
	return t.Transport.NewReceivePackSession(&copy, auth)
}
func init() {
	gitClient.InstallProtocol(installAuthScheme, installAuthTransport{gitHTTP.NewClientWithOptions(nil, &gitHTTP.ClientOptions{RedirectPolicy: gitHTTP.NoFollowRedirects})})
}
func installAuthenticatedURL(raw string, auth transport.AuthMethod) string {
	if auth != nil {
		return installAuthScheme + "://" + strings.TrimPrefix(raw, "https://")
	}
	return raw
}

// A provider creates a new review branch at an exact commit, then opens a
// review. It never updates an existing branch or merges the review.
type installReviewProvider interface {
	CreateBranch(branch, baseSHA string) error
	OpenReview(branch, base, title string) (string, error)
}

type installHostedReview struct {
	client                           *http.Client
	provider, api, token, reviewHost string
}

func installReviewKind(raw, requested string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", fmt.Errorf("hosted review requires a credential-free HTTPS repository URL")
	}
	host := strings.ToLower(u.Hostname())
	if requested == "" {
		switch host {
		case "github.com":
			requested = "github"
		case "gitlab.com":
			requested = "gitlab"
		default:
			return "", fmt.Errorf("unknown review host; select --to-provider gitlab for a self-hosted GitLab, or explicitly choose --mode push")
		}
	}
	if requested != "github" && requested != "gitlab" {
		return "", fmt.Errorf("unsupported review provider; want github or gitlab")
	}
	if requested == "github" && (host != "github.com" || (u.Port() != "" && u.Port() != "443")) {
		return "", fmt.Errorf("GitHub review currently supports github.com only")
	}
	if host == "github.com" && requested != "github" || host == "gitlab.com" && requested != "gitlab" {
		return "", fmt.Errorf("review provider does not match the destination host")
	}
	return requested, nil
}

func newInstallHostedReview(raw, requested, token string) (*installHostedReview, error) {
	kind, err := installReviewKind(raw, requested)
	if err != nil {
		return nil, err
	}
	if token == "" {
		return nil, fmt.Errorf("hosted review requires --to-token-env naming the existing authorization token environment variable")
	}
	u, _ := url.Parse(raw)
	project := strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git")
	parts := strings.Split(project, "/")
	if len(parts) < 2 || (kind == "github" && len(parts) != 2) {
		return nil, fmt.Errorf("invalid hosted repository path")
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return nil, fmt.Errorf("invalid hosted repository path")
		}
	}
	base := "https://" + u.Host + "/api/v4/projects/" + url.PathEscape(project)
	if kind == "github" {
		base = "https://api.github.com/repos/" + url.PathEscape(parts[0]) + "/" + url.PathEscape(parts[1])
	}
	return &installHostedReview{provider: kind, api: base, token: token, reviewHost: u.Host, client: &http.Client{
		Timeout: 30 * time.Second,
		// Never redirect an authenticated provider write to another endpoint.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// Read only the explicit environment variable chosen at the CLI boundary.
func readInstallToken(name string, lookup func(string) (string, bool)) (string, error) {
	if name == "" {
		return "", nil
	}
	if name[0] >= '0' && name[0] <= '9' {
		return "", fmt.Errorf("invalid token environment variable name")
	}
	for _, c := range name {
		if c != '_' && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
			return "", fmt.Errorf("invalid token environment variable name")
		}
	}
	value, ok := lookup(name)
	if !ok || value == "" {
		return "", fmt.Errorf("selected token environment variable is unset or empty")
	}
	return value, nil
}

// Credential use is explicit, scoped to one HTTPS endpoint and never written
// into the URL, Git config, structured result, error or command line.
func installHTTPSAuth(raw, user, token string) (transport.AuthMethod, error) {
	if token == "" {
		if user != "" {
			return nil, fmt.Errorf("HTTPS token user requires a token environment variable")
		}
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("token authentication requires HTTPS")
	}
	if user == "" {
		switch strings.ToLower(u.Hostname()) {
		case "github.com":
			user = "x-access-token"
		case "gitlab.com":
			user = "oauth2"
		default:
			return nil, fmt.Errorf("explicit token username required for this HTTPS host")
		}
	}
	return &gitHTTP.BasicAuth{Username: user, Password: token}, nil
}

func (p *installHostedReview) post(path string, body map[string]string, result any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, p.api+path, bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("cannot build review provider request")
	}
	req.Header.Set("Content-Type", "application/json")
	if p.provider == "github" {
		req.Header.Set("Authorization", "Bearer "+p.token)
		req.Header.Set("Accept", "application/vnd.github+json")
	} else {
		req.Header.Set("PRIVATE-TOKEN", p.token)
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return fmt.Errorf("%s review provider request failed", p.provider)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusCreated {
		// Host error bodies can include submitted credentials or other secrets.
		return fmt.Errorf("%s review provider refused request (HTTP %d)", p.provider, resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(result); err != nil {
		return fmt.Errorf("cannot decode %s review provider response", p.provider)
	}
	return nil
}

func (p *installHostedReview) CreateBranch(branch, baseSHA string) error {
	var r struct {
		Ref, Name string
		Object    struct{ SHA string }
		Commit    struct{ ID string }
	}
	if p.provider == "github" {
		if err := p.post("/git/refs", map[string]string{"ref": "refs/heads/" + branch, "sha": baseSHA}, &r); err != nil {
			return err
		}
		if r.Ref != "refs/heads/"+branch || r.Object.SHA != baseSHA {
			return fmt.Errorf("GitHub returned an unexpected new review branch")
		}
	} else {
		if err := p.post("/repository/branches", map[string]string{"branch": branch, "ref": baseSHA}, &r); err != nil {
			return err
		}
		if r.Name != branch || r.Commit.ID != baseSHA {
			return fmt.Errorf("GitLab returned an unexpected new review branch")
		}
	}
	return nil
}

func (p *installHostedReview) OpenReview(branch, base, title string) (string, error) {
	var r struct {
		HTMLURL string `json:"html_url"`
		WebURL  string `json:"web_url"`
	}
	if p.provider == "github" {
		if err := p.post("/pulls", map[string]string{"head": branch, "base": base, "title": title}, &r); err != nil {
			return "", err
		}
	} else {
		if err := p.post("/merge_requests", map[string]string{"source_branch": branch, "target_branch": base, "title": title}, &r); err != nil {
			return "", err
		}
	}
	link := r.HTMLURL
	if p.provider == "gitlab" {
		link = r.WebURL
	}
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, p.reviewHost) || u.User != nil {
		return "", fmt.Errorf("review provider returned an invalid review URL")
	}
	return link, nil
}

func installReviewBranch(requested, base, scope, sha string) (string, error) {
	if strings.HasPrefix(requested, "refs/") && !strings.HasPrefix(requested, "refs/heads/") {
		return "", fmt.Errorf("review branch must be a branch name or refs/heads/ reference")
	}
	branch := strings.TrimPrefix(requested, "refs/heads/")
	if branch == "" {
		var random [8]byte
		if _, err := rand.Read(random[:]); err != nil {
			return "", err
		}
		if !plumbing.IsHash(sha) {
			return "", fmt.Errorf("invalid verified commit for review branch")
		}
		branch = "g2/install/" + scope + "-" + sha[:12] + "-" + hex.EncodeToString(random[:])
	}
	ref := plumbing.NewBranchReferenceName(branch)
	if ref.String() == base || ref.Validate() != nil {
		return "", fmt.Errorf("review branch must differ from the base and be a valid Git branch")
	}
	return branch, nil
}
