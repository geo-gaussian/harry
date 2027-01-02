package command

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
)

func TestImageIdentityHelpers(t *testing.T) {
	identities := []struct {
		row  map[string]any
		want string
	}{
		{row: map[string]any{"identity": "demo:latest"}, want: "demo:latest"},
		{row: map[string]any{"repository": "demo", "tag": "latest"}, want: "demo:latest"},
		{row: map[string]any{"repository": "demo"}, want: "demo"},
		{row: map[string]any{"tag": "latest"}, want: "latest"},
		{row: map[string]any{"other": "x"}, want: "-"},
	}
	for _, testCase := range identities {
		if got := imageIdentityCell(testCase.row); got != testCase.want {
			t.Errorf("imageIdentityCell(%v) = %q, want %q", testCase.row, got, testCase.want)
		}
	}
	if shortDigestCell("") != "-" ||
		shortDigestCell("sha256:abc") != "sha256:abc" ||
		shortDigestCell("sha256:0123456789abcdef") != "sha256:0123456789ab" {
		t.Error("shortDigestCell mismatch")
	}
}

func TestFormatSizeAndAgeHelpers(t *testing.T) {
	sizes := map[int64]string{
		512: "512B", 1024: "1.0KB", 1024 * 1024: "1.0MB",
		1024 * 1024 * 1024: "1.0GB", 1024 * 1024 * 1024 * 1024: "1.0TB",
	}
	for size, want := range sizes {
		if got := humanSizeBytes(size); got != want {
			t.Errorf("humanSizeBytes(%d) = %q, want %q", size, got, want)
		}
	}
	if got := humanSizeCell(json.Number("1024")); got != "1.0KB" {
		t.Errorf("humanSizeCell = %q", got)
	}
	if got := humanSizeCell("bad"); got != "-" {
		t.Errorf("humanSizeCell string = %q", got)
	}
	now := time.Now().UTC()
	if got := ageCell(now)("bad"); got != "-" {
		t.Errorf("ageCell invalid = %q", got)
	}
	if got := ageCell(now)(json.Number("1")); got != "-" {
		t.Errorf("ageCell number = %q", got)
	}
	for age, want := range map[time.Duration]string{
		-time.Minute:         "0s",
		30 * time.Second:     "30s",
		5 * time.Minute:      "5m",
		5 * time.Hour:        "5h",
		48 * time.Hour:       "2d",
		400 * 24 * time.Hour: "1y",
	} {
		created := now.Add(-age)
		if got := humanAge(now, created); got != want {
			t.Errorf("humanAge(%s) = %q, want %q", age, got, want)
		}
	}
	created := now.Add(-time.Hour).Format(time.RFC3339Nano)
	if got := ageCell(now)(created); got != "1h" {
		t.Errorf("ageCell = %q", got)
	}
	if got := ageCell(now)(time.Time{}.Format(time.RFC3339Nano)); got != "-" {
		t.Errorf("ageCell zero = %q", got)
	}
}

func TestImageOutputIdentityHelpers(t *testing.T) {
	identities := []struct {
		record imageOutputRecord
		want   string
	}{
		{record: imageOutputRecord{Identity: "demo:latest"}, want: "demo:latest"},
		{record: imageOutputRecord{Repository: "demo", Tag: "latest"}, want: "demo:latest"},
		{record: imageOutputRecord{Repository: "demo"}, want: "demo"},
		{record: imageOutputRecord{Tag: "latest"}, want: "latest"},
		{record: imageOutputRecord{}, want: "-"},
	}
	for _, testCase := range identities {
		if got := imageIdentityValue(testCase.record); got != testCase.want {
			t.Errorf("imageIdentityValue(%+v) = %q, want %q", testCase.record, got, testCase.want)
		}
	}
	image := imageOutput(jail.Image{Labels: map[string]string{"legacy": "yes"}})
	if image.Config.Labels["legacy"] != "yes" || len(imageOutputs(nil)) != 0 {
		t.Errorf("imageOutput = %+v", image)
	}
	redacted := imageOutput(jail.Image{SourceURL: "https://example.test/base?token=secret"})
	if redacted.SourceURL != "https://example.test/base?token=***" ||
		strings.Contains(redacted.SourceURL, "secret") {
		t.Errorf("imageOutput source URL = %q", redacted.SourceURL)
	}
}

func TestImageHealthcheckCell(t *testing.T) {
	active := map[string]any{"config": map[string]any{
		"healthcheck": map[string]any{
			"form": "shell", "command": "check", "interval": "30s", "timeout": "5s",
			"start_period": "0s", "retries": float64(0),
		},
		"healthcheck_cleared": false,
	}}
	if got := imageHealthcheckCell(active); got != "shell check interval=30s timeout=5s start_period=0s retries=0" {
		t.Errorf("active image healthcheck cell = %q", got)
	}
	cleared := map[string]any{"config": map[string]any{
		"healthcheck": nil, "healthcheck_cleared": true,
	}}
	if got := imageHealthcheckCell(cleared); got != "NONE (cleared)" {
		t.Errorf("cleared image healthcheck cell = %q", got)
	}
	unset := map[string]any{"config": map[string]any{
		"healthcheck": nil, "healthcheck_cleared": false,
	}}
	if got := imageHealthcheckCell(unset); got != "-" {
		t.Errorf("unset image healthcheck cell = %q", got)
	}
	if got := imageHealthcheckCell(map[string]any{}); got != "-" {
		t.Errorf("missing config image healthcheck cell = %q", got)
	}
}
