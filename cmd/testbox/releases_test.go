package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

const testTrainPage = `<!doctype html>
<a href="./TrueNAS-SCALE-Goldeye/?wrap=1">TrueNAS-SCALE-Goldeye/</a>
<a href="./TrueNAS-SCALE-Fangtooth/?wrap=1">TrueNAS-SCALE-Fangtooth/</a>
<a href="./TrueNAS-27/?wrap=1">TrueNAS-27/</a>
<a href="./TrueNAS-28/?wrap=1">TrueNAS-28/</a>
<a href="./TrueNAS-Fangtooth/?wrap=1">TrueNAS-Fangtooth/</a>
<a href="./TrueNAS-27-BETA/?wrap=1">TrueNAS-27-BETA/</a>
<a href="./TrueNAS-27-RC/?wrap=1">TrueNAS-27-RC/</a>
<a href="./TrueNAS-27-Nightlies/?wrap=1">TrueNAS-27-Nightlies/</a>`

func releaseDatasets(t *testing.T) map[string]string {
	t.Helper()
	checksum := strings.Repeat("b", 64)
	return map[string]string{
		"/scale/": testTrainPage,
		"/scale/TrueNAS-SCALE-Goldeye/releases.json": releaseJSON(t, map[string]string{
			"25.10.8":       "TrueNAS-SCALE-25.10.8.update",
			"25.10.10":      "TrueNAS-SCALE-25.10.10.update",
			"25.10.11-RC.1": "TrueNAS-SCALE-25.10.11-RC.1.update",
		}),
		"/scale/TrueNAS-SCALE-Fangtooth/releases.json": releaseJSON(t, map[string]string{
			"25.04.2.6": "TrueNAS-SCALE-25.04.2.6.update",
		}),
		"/scale/TrueNAS-27/releases.json": releaseJSON(t, map[string]string{
			"27.0.0": "TrueNAS-27.0.0.update",
			"27.0.1": "TrueNAS-27.0.1.update",
		}),
		"/scale/TrueNAS-28/releases.json": releaseJSON(t, map[string]string{
			"28.0.0": "TrueNAS-28.0.0.update",
		}),
		"/TrueNAS-27/27.0.1/TrueNAS-27.0.1.iso.sha256": checksum,
	}
}

func releaseJSON(t *testing.T, releases map[string]string) string {
	t.Helper()
	entries := make(map[string]updateRelease, len(releases))
	for version, filename := range releases {
		entries[version] = updateRelease{Version: version, Filename: filename}
	}
	body, err := json.Marshal(entries)
	if err != nil {
		t.Fatalf("marshal release fixture: %v", err)
	}
	return string(body)
}

func releaseServer(t *testing.T) *httptest.Server {
	t.Helper()
	datasets := releaseDatasets(t)
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "BETA") || strings.Contains(r.URL.Path, "Nightlies") {
			t.Errorf("unstable train requested: %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		body, ok := datasets[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		writeFixture(t, w, body)
	}))
}

func writeFixture(t *testing.T, w http.ResponseWriter, body string) {
	t.Helper()
	if _, err := w.Write([]byte(body)); err != nil {
		t.Errorf("write response fixture: %v", err)
	}
}

func TestLatestVersions(t *testing.T) {
	server := releaseServer(t)
	defer server.Close()

	got, err := latestVersions(context.Background(), server.Client(), server.URL)
	if err != nil {
		t.Fatalf("latestVersions: %v", err)
	}
	want := []string{"25.10.10", "27.0.1", "28.0.0"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("latestVersions = %v, want %v", got, want)
	}
}

func TestResolveRelease(t *testing.T) {
	server := releaseServer(t)
	defer server.Close()

	got, err := resolveRelease(context.Background(), server.Client(), server.URL, server.URL, "27.0.1")
	if err != nil {
		t.Fatalf("resolveRelease: %v", err)
	}
	if want := server.URL + "/TrueNAS-27/27.0.1/TrueNAS-27.0.1.iso"; got.URL != want {
		t.Errorf("URL = %q, want %q", got.URL, want)
	}
	if want := strings.Repeat("b", 64); got.SHA256 != want {
		t.Errorf("SHA256 = %q, want %q", got.SHA256, want)
	}
}

func TestResolveReleaseRejectsUnsupportedVersion(t *testing.T) {
	cases := []struct {
		name    string
		version string
		want    string
	}{
		{name: "partial support line", version: "25.04.2.6", want: "older than"},
		{name: "not a version", version: "../27.0.0", want: "invalid TrueNAS version"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := releaseServer(t)
			defer server.Close()
			_, err := resolveRelease(context.Background(), server.Client(), server.URL, server.URL, tc.version)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestResolveReleaseRejectsBadChecksum(t *testing.T) {
	datasets := releaseDatasets(t)
	datasets["/TrueNAS-27/27.0.1/TrueNAS-27.0.1.iso.sha256"] = "<html>not a checksum</html>"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := datasets[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		writeFixture(t, w, body)
	}))
	defer server.Close()

	_, err := resolveRelease(context.Background(), server.Client(), server.URL, server.URL, "27.0.1")
	if err == nil || !strings.Contains(err.Error(), "invalid SHA-256") {
		t.Fatalf("err = %v, want invalid SHA-256", err)
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{a: "25.04.2.6", b: "25.10.0", want: -1},
		{a: "25.10.10", b: "25.10.8", want: 1},
		{a: "27.0", b: "27.0.0", want: 0},
	}
	for _, tc := range cases {
		av, aok := parseVersion(tc.a)
		bv, bok := parseVersion(tc.b)
		if !aok || !bok {
			t.Fatalf("parseVersion rejected %q or %q", tc.a, tc.b)
		}
		if got := compareVersions(av, bv); got != tc.want {
			t.Errorf("compareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}
