package image

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixtureManifest(t *testing.T, arch string) []byte {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "image", "14.5-RELEASE", arch, "MANIFEST"))
	if err != nil {
		t.Fatalf("read %s MANIFEST: %v", arch, err)
	}
	return data
}

func TestParseManifestFromFixtures(t *testing.T) {
	cases := map[string]string{
		"amd64": "sha256:d16b68fe0e9e136ce67ab1084042c848bbffecd1eb295f206bd1c6785deb45a4",
		"arm64": "sha256:4b7a61ed4ddbd598b5048d5800898ba0d43dcba4cdb12ba58302e0202eaa26aa",
	}
	for arch, want := range cases {
		t.Run(arch, func(t *testing.T) {
			got, err := ParseManifest(fixtureManifest(t, arch), "base.txz")
			if err != nil {
				t.Fatalf("ParseManifest error: %v", err)
			}
			if got != want {
				t.Errorf("checksum = %q, want %q", got, want)
			}
		})
	}
}

func TestParseManifestErrors(t *testing.T) {
	hash := strings.Repeat("a", 64)
	cases := []struct {
		name string
		data string
	}{
		{name: "empty", data: ""},
		{name: "missing", data: "kernel.txz\t" + hash + "\t1\tkernel\n"},
		{name: "duplicate", data: "base.txz\t" + hash + "\nbase.txz\t" + hash + "\n"},
		{name: "malformed", data: "base.txz\tnot-a-hash\n"},
		{name: "short line", data: "base.txz\n"},
		{name: "other file", data: "kernel.txz\n"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := ParseManifest([]byte(testCase.data), "base.txz"); !errors.Is(err, ErrChecksumUnavailable) {
				t.Fatalf("ParseManifest error = %v, want ErrChecksumUnavailable", err)
			}
		})
	}
}

func TestParseManifestAcceptsCRLF(t *testing.T) {
	hash := strings.Repeat("a", 64)
	got, err := ParseManifest([]byte("base.txz\t"+hash+"\t1\tbase\r\n"), "base.txz")
	if err != nil {
		t.Fatalf("ParseManifest error: %v", err)
	}
	if got != "sha256:"+hash {
		t.Errorf("checksum = %q", got)
	}
}

func TestFetchChecksum(t *testing.T) {
	manifest := fixtureManifest(t, "amd64")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(manifest)
	}))
	defer server.Close()

	got, err := FetchChecksum(context.Background(), server.Client(), server.URL, "base.txz")
	if err != nil {
		t.Fatalf("FetchChecksum error: %v", err)
	}
	if !strings.HasPrefix(got, "sha256:") {
		t.Errorf("checksum = %q", got)
	}
}

func TestFetchChecksumUsesTheDefaultClient(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("base.txz\t" + strings.Repeat("a", 64) + "\n"))
	}))
	defer server.Close()

	if _, err := FetchChecksum(context.Background(), nil, server.URL, "base.txz"); err != nil {
		t.Fatalf("FetchChecksum error: %v", err)
	}
}

func TestFetchChecksumReportsFailures(t *testing.T) {
	cases := []struct {
		name   string
		client *http.Client
		url    string
		status int
		body   string
	}{
		{name: "not found", client: nil, status: http.StatusNotFound},
		{name: "invalid url", client: http.DefaultClient, url: "://bad"},
		{
			name: "transport",
			client: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return nil, errors.New("network down")
			})},
			status: http.StatusOK,
		},
		{
			name: "body read",
			client: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Body: errorBody{}}, nil
			})},
			status: http.StatusOK,
		},
		{name: "parse", client: nil, status: http.StatusOK, body: "kernel.txz\n"},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(testCase.status)
				_, _ = fmt.Fprint(w, testCase.body)
			}))
			defer server.Close()

			client := testCase.client
			if client == nil && testCase.url == "" {
				client = server.Client()
			}
			url := testCase.url
			if url == "" {
				url = server.URL
			}
			if _, err := FetchChecksum(context.Background(), client, url, "base.txz"); !errors.Is(
				err,
				ErrChecksumUnavailable,
			) {
				t.Fatalf("FetchChecksum error = %v, want ErrChecksumUnavailable", err)
			}
		})
	}
}

func TestVerifyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "base.txz")
	if err := os.WriteFile(path, []byte("hello"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	sum := sha256.Sum256([]byte("hello"))
	checksum := fmt.Sprintf("sha256:%x", sum)

	if err := VerifyFile(path, checksum); err != nil {
		t.Fatalf("VerifyFile error: %v", err)
	}
	if err := VerifyFile(path, strings.TrimPrefix(checksum, "sha256:")); err != nil {
		t.Fatalf("VerifyFile with bare hex error: %v", err)
	}
	if err := VerifyFile(path, strings.ToUpper(checksum)); err != nil {
		t.Fatalf("VerifyFile with uppercase checksum error: %v", err)
	}
	if err := VerifyFile(path, "sha256:"+strings.Repeat("0", 64)); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("VerifyFile error = %v, want ErrChecksumMismatch", err)
	}
}

func TestVerifyFileReportsUnavailableInput(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	if err := VerifyFile(missing, "sha256:"+strings.Repeat("a", 64)); !errors.Is(err, ErrChecksumUnavailable) {
		t.Fatalf("VerifyFile missing error = %v, want ErrChecksumUnavailable", err)
	}

	directory := t.TempDir()
	if err := VerifyFile(directory, "sha256:"+strings.Repeat("a", 64)); !errors.Is(err, ErrChecksumUnavailable) {
		t.Fatalf("VerifyFile directory error = %v, want ErrChecksumUnavailable", err)
	}
}
