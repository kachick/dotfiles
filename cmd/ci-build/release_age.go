package main

import (
	"encoding/json/v2"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	defaultMinReleaseAge    = 3 * 24 * time.Hour
	draftUntilTrailerPrefix = "Draft-Until: "
)

type releaseAgeDecision struct {
	Wait                 bool
	PublishedAt          time.Time
	ReadyAt              time.Time
	MinAgeDisabledReason string
	Unfree               bool
}

type packageGitHubSource struct {
	Owner string `json:"owner"`
	Repo  string `json:"repo"`
	Tag   string `json:"tag"`
	Rev   string `json:"rev"`
}

func hasDraftUntilTrailer(commitMsg string) bool {
	for line := range strings.SplitSeq(commitMsg, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), draftUntilTrailerPrefix) {
			return true
		}
	}
	return false
}

func evaluatePackageReleaseAge(pkgName string, cfg PackageConfig, now time.Time, e updatePREnv) (releaseAgeDecision, error) {
	if cfg.Unfree {
		return releaseAgeDecision{Unfree: true}, nil
	}
	if cfg.MinAge == "none" {
		return releaseAgeDecision{MinAgeDisabledReason: strings.TrimSpace(cfg.Note)}, nil
	}

	src, err := evalPackageGitHubSource(pkgName, e)
	if err != nil {
		return releaseAgeDecision{}, err
	}

	publishedAt, err := fetchGitHubReleaseTime(src, e)
	if err != nil {
		return releaseAgeDecision{}, err
	}

	publishedUTC := publishedAt.UTC()
	readyAt := publishedUTC.Add(defaultMinReleaseAge)
	return releaseAgeDecision{
		Wait:        now.UTC().Before(readyAt),
		PublishedAt: publishedUTC,
		ReadyAt:     readyAt,
	}, nil
}

func evalPackageGitHubSource(pkgName string, e updatePREnv) (packageGitHubSource, error) {
	expr := fmt.Sprintf(`
let
  flake = builtins.getFlake (toString ./.);
  pkg = flake.packages.${builtins.currentSystem}.%q;
  src = pkg.src or null;
in
{
  owner = if src != null && (src.owner or null) != null then src.owner else "";
  repo = if src != null && (src.repo or null) != null then src.repo else "";
  tag = if src != null && (src.tag or null) != null then src.tag else "";
  rev = if src != null && (src.rev or null) != null then src.rev else "";
}
`, pkgName)

	out, err := e.cmdOutput("nix", "eval", "--impure", "--json", "--expr", expr)
	if err != nil {
		return packageGitHubSource{}, fmt.Errorf("evaluating GitHub source for %s: %w", pkgName, err)
	}

	var src packageGitHubSource
	if err := json.Unmarshal(out, &src); err != nil {
		return packageGitHubSource{}, fmt.Errorf("parsing GitHub source JSON for %s: %w", pkgName, err)
	}
	if src.Owner == "" || src.Repo == "" || (src.Tag == "" && src.Rev == "") {
		return packageGitHubSource{}, fmt.Errorf("%s: missing GitHub src metadata (owner=%q repo=%q tag=%q rev=%q)", pkgName, src.Owner, src.Repo, src.Tag, src.Rev)
	}
	return src, nil
}

func fetchGitHubReleaseTime(src packageGitHubSource, e updatePREnv) (time.Time, error) {
	owner := url.PathEscape(src.Owner)
	repo := url.PathEscape(src.Repo)

	var releaseErr error
	if src.Tag != "" {
		endpoint := fmt.Sprintf("repos/%s/%s/releases/tags/%s", owner, repo, url.PathEscape(src.Tag))
		out, err := e.cmdOutput("gh", "api", "-X", "GET", endpoint)
		if err == nil {
			var rel struct {
				PublishedAt string `json:"published_at"`
				CreatedAt   string `json:"created_at"`
			}
			if unmarshalErr := json.Unmarshal(out, &rel); unmarshalErr != nil {
				return time.Time{}, fmt.Errorf("parsing GitHub release JSON for %s/%s@%s: %w", src.Owner, src.Repo, src.Tag, unmarshalErr)
			}
			ts := strings.TrimSpace(rel.PublishedAt)
			if ts == "" {
				ts = strings.TrimSpace(rel.CreatedAt)
			}
			if ts != "" {
				parsed, parseErr := time.Parse(time.RFC3339, ts)
				if parseErr != nil {
					return time.Time{}, fmt.Errorf("parsing GitHub release timestamp %q: %w", ts, parseErr)
				}
				return parsed.UTC(), nil
			}
		} else {
			releaseErr = err
		}
	}

	// Fall back to the commit timestamp for tag-only releases that have no GitHub Release object.
	ref := src.Tag
	if ref == "" {
		ref = src.Rev
	}
	endpoint := fmt.Sprintf("repos/%s/%s/commits/%s", owner, repo, url.PathEscape(ref))
	out, err := e.cmdOutput("gh", "api", "-X", "GET", endpoint)
	if err != nil {
		if releaseErr != nil {
			return time.Time{}, fmt.Errorf("fetching release (%v) and commit (%w) time for %s/%s@%s", releaseErr, err, src.Owner, src.Repo, ref)
		}
		return time.Time{}, fmt.Errorf("fetching commit time for %s/%s@%s: %w", src.Owner, src.Repo, ref, err)
	}

	var commit struct {
		Commit struct {
			Committer struct {
				Date string `json:"date"`
			} `json:"committer"`
			Author struct {
				Date string `json:"date"`
			} `json:"author"`
		} `json:"commit"`
	}
	if err := json.Unmarshal(out, &commit); err != nil {
		return time.Time{}, fmt.Errorf("parsing GitHub commit JSON for %s/%s@%s: %w", src.Owner, src.Repo, ref, err)
	}
	ts := strings.TrimSpace(commit.Commit.Committer.Date)
	if ts == "" {
		ts = strings.TrimSpace(commit.Commit.Author.Date)
	}
	if ts == "" {
		return time.Time{}, fmt.Errorf("GitHub commit %s/%s@%s has no timestamp", src.Owner, src.Repo, ref)
	}
	parsed, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return time.Time{}, fmt.Errorf("parsing GitHub commit timestamp %q: %w", ts, err)
	}
	return parsed.UTC(), nil
}

func formatUpdatePRBody(pkgName string, d releaseAgeDecision) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Updating `%s` to the latest version.\n", pkgName)

	switch {
	case d.Unfree:
		return b.String()
	case d.MinAgeDisabledReason != "":
		fmt.Fprintf(&b, "\nNote: Minimum release age check is disabled for this package (%s).\n", d.MinAgeDisabledReason)
		return b.String()
	case d.Wait:
		fmt.Fprintf(&b, "\n- Release published: `%s`\n", d.PublishedAt.UTC().Format(time.RFC3339))
		fmt.Fprintf(&b, "- Minimum release age: %d days\n", int(defaultMinReleaseAge/(24*time.Hour)))
		fmt.Fprintf(&b, "- Scheduled to mark ready on or after: `%s`\n", d.ReadyAt.UTC().Format(time.RFC3339))
		b.WriteString("\nThis PR stays in draft until the release reaches the minimum age.\n")
		return b.String()
	default:
		fmt.Fprintf(&b, "\n- Release published: `%s`\n", d.PublishedAt.UTC().Format(time.RFC3339))
		fmt.Fprintf(&b, "- Minimum release age: %d days (satisfied)\n", int(defaultMinReleaseAge/(24*time.Hour)))
		return b.String()
	}
}
