package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	defaultUpdateURL   = "https://update.sys.truenas.net"
	defaultDownloadURL = "https://download.sys.truenas.net"

	// minAcceptanceRelease is the oldest TrueNAS line the full acceptance suite
	// passes on. 25.04 is only partly supported and is not a release gate.
	minAcceptanceRelease = "25.10"

	// maxManifestBytes bounds one update-server response. The largest train
	// listing is under 50 KiB.
	maxManifestBytes = 4 << 20
)

var (
	errNotFound    = errors.New("not found")
	trainLinkRE    = regexp.MustCompile(`href="\./([A-Za-z0-9][A-Za-z0-9._-]*)/\?wrap=1"`)
	pathTokenRE    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	sha256HexRE    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	unstableTokens = []string{"nightl", "beta", "alpha", "prerelease", "master", "orig", "backup"}
)

type version struct {
	parts []int
}

type updateRelease struct {
	Filename string `json:"filename"`
	Version  string `json:"version"`
}

type releaseInfo struct {
	version version
	raw     string
	train   string
	isoFile string
}

type resolvedRelease struct {
	URL    string
	SHA256 string
}

func parseVersion(raw string) (version, bool) {
	parts := strings.Split(raw, ".")
	if len(parts) < 2 || len(parts) > 4 {
		return version{}, false
	}
	nums := make([]int, len(parts))
	for i, part := range parts {
		if part == "" {
			return version{}, false
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return version{}, false
			}
		}
		n, err := strconv.Atoi(part)
		if err != nil {
			return version{}, false
		}
		nums[i] = n
	}
	return version{parts: nums}, true
}

func compareVersions(a, b version) int {
	n := max(len(a.parts), len(b.parts))
	for i := range n {
		av, bv := 0, 0
		if i < len(a.parts) {
			av = a.parts[i]
		}
		if i < len(b.parts) {
			bv = b.parts[i]
		}
		if av < bv {
			return -1
		}
		if av > bv {
			return 1
		}
	}
	return 0
}

func newestByLine(all []releaseInfo) []releaseInfo {
	best := make(map[[2]int]releaseInfo)
	for _, release := range all {
		line := [2]int{release.version.parts[0], release.version.parts[1]}
		current, ok := best[line]
		if !ok || betterRelease(release, current) {
			best[line] = release
		}
	}
	out := make([]releaseInfo, 0, len(best))
	for _, release := range best {
		out = append(out, release)
	}
	sort.Slice(out, func(i, j int) bool {
		return compareVersions(out[i].version, out[j].version) < 0
	})
	return out
}

func betterRelease(a, b releaseInfo) bool {
	cmp := compareVersions(a.version, b.version)
	if cmp != 0 {
		return cmp > 0
	}
	return a.train < b.train
}

func stableTrain(name string) bool {
	lower := strings.ToLower(name)
	if slices.ContainsFunc(unstableTokens, func(token string) bool {
		return strings.Contains(lower, token)
	}) {
		return false
	}
	return !strings.HasSuffix(lower, "-rc") && !strings.Contains(lower, "-rc-")
}

func fetchURL(ctx context.Context, client *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("build request for %s: %w", url, err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("%s: %w", url, errNotFound)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch %s: status %s", url, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxManifestBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", url, err)
	}
	if len(body) > maxManifestBytes {
		return nil, fmt.Errorf("read %s: response exceeds %d bytes", url, maxManifestBytes)
	}
	return body, nil
}

func fetchTrains(ctx context.Context, client *http.Client, updateBase string) ([]string, error) {
	body, err := fetchURL(ctx, client, strings.TrimRight(updateBase, "/")+"/scale/")
	if err != nil {
		return nil, err
	}
	matches := trainLinkRE.FindAllSubmatch(body, -1)
	seen := make(map[string]bool)
	names := make([]string, 0, len(matches))
	for _, match := range matches {
		name := string(match[1])
		if pathTokenRE.MatchString(name) && !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names, nil
}

func isoFilename(updateFile string) (string, error) {
	base, ok := strings.CutSuffix(updateFile, ".update")
	if !ok || !pathTokenRE.MatchString(base) {
		return "", fmt.Errorf("unexpected release filename %q", updateFile)
	}
	return base + ".iso", nil
}

func trainReleases(ctx context.Context, client *http.Client, updateBase, train string) ([]updateRelease, error) {
	url := strings.TrimRight(updateBase, "/") + "/scale/" + train + "/releases.json"
	body, err := fetchURL(ctx, client, url)
	if err != nil {
		return nil, err
	}
	var raw map[string]updateRelease
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("parse %s: %w", url, err)
	}
	releases := make([]updateRelease, 0, len(raw))
	for key, entry := range raw {
		if _, ok := parseVersion(key); !ok {
			continue
		}
		if entry.Version != key {
			return nil, fmt.Errorf("%s: release %q has version %q", url, key, entry.Version)
		}
		iso, err := isoFilename(entry.Filename)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", url, err)
		}
		releases = append(releases, updateRelease{Version: key, Filename: iso})
	}
	return releases, nil
}

func loadReleases(ctx context.Context, client *http.Client, updateBase string) ([]releaseInfo, error) {
	minimum, _ := parseVersion(minAcceptanceRelease)
	trains, err := fetchTrains(ctx, client, updateBase)
	if err != nil {
		return nil, err
	}
	var all []releaseInfo
	for _, train := range trains {
		if !stableTrain(train) {
			continue
		}
		releases, err := trainReleases(ctx, client, updateBase, train)
		if errors.Is(err, errNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, release := range releases {
			parsed, _ := parseVersion(release.Version)
			if compareVersions(parsed, minimum) < 0 {
				continue
			}
			all = append(all, releaseInfo{
				version: parsed, raw: release.Version, train: train, isoFile: release.Filename,
			})
		}
	}
	return all, nil
}

func latestVersions(ctx context.Context, client *http.Client, updateBase string) ([]string, error) {
	all, err := loadReleases(ctx, client, updateBase)
	if err != nil {
		return nil, err
	}
	newest := newestByLine(all)
	versions := make([]string, len(newest))
	for i, release := range newest {
		versions[i] = release.raw
	}
	return versions, nil
}

func resolveRelease(ctx context.Context, client *http.Client, updateBase, downloadBase, requested string) (resolvedRelease, error) {
	requestedVersion, ok := parseVersion(requested)
	if !ok {
		return resolvedRelease{}, fmt.Errorf("invalid TrueNAS version %q", requested)
	}
	minimum, _ := parseVersion(minAcceptanceRelease)
	if compareVersions(requestedVersion, minimum) < 0 {
		return resolvedRelease{}, fmt.Errorf("TrueNAS %s is older than the fully supported %s line", requested, minAcceptanceRelease)
	}
	all, err := loadReleases(ctx, client, updateBase)
	if err != nil {
		return resolvedRelease{}, err
	}
	var chosen *releaseInfo
	for i := range all {
		if all[i].raw != requested {
			continue
		}
		if chosen == nil || all[i].train < chosen.train {
			chosen = &all[i]
		}
	}
	if chosen == nil {
		return resolvedRelease{}, fmt.Errorf("no stable TrueNAS release %s found", requested)
	}
	isoURL := strings.TrimRight(downloadBase, "/") + "/" + chosen.train + "/" + chosen.raw + "/" + chosen.isoFile
	body, err := fetchURL(ctx, client, isoURL+".sha256")
	if err != nil {
		return resolvedRelease{}, err
	}
	checksum := strings.TrimSpace(string(body))
	if !sha256HexRE.MatchString(checksum) {
		return resolvedRelease{}, fmt.Errorf("invalid SHA-256 for %s", isoURL)
	}
	return resolvedRelease{URL: isoURL, SHA256: checksum}, nil
}

func runQuery(ctx context.Context, args []string, out io.Writer) error {
	client := &http.Client{}
	switch {
	case len(args) == 1 && args[0] == "releases":
		versions, err := latestVersions(ctx, client, defaultUpdateURL)
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(versions)
	case len(args) == 2 && args[0] == "resolve":
		resolved, err := resolveRelease(ctx, client, defaultUpdateURL, defaultDownloadURL, args[1])
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintln(out, resolved.URL); err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, resolved.SHA256)
		return err
	default:
		return fmt.Errorf("usage: testbox releases | testbox resolve VERSION")
	}
}

func printQuery(args []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	return runQuery(ctx, args, os.Stdout)
}
