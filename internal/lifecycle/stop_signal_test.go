package lifecycle

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
)

func TestStopSignalPrecedenceAndValidation(t *testing.T) {
	record := stopJail("a1b2c3d4e5", "demo", jail.StateRunning)
	record.StopSignal = "SIGQUIT"
	record.Image = jail.ImageRef{
		Identity:   "demo:latest@sha256:" + strings.Repeat("a", 64),
		Repository: "demo", Tag: "latest", Digest: "sha256:" + strings.Repeat("a", 64),
	}
	image := jail.Image{
		Identity: record.Image.Identity, Repository: "demo", Tag: "latest",
		Digest: record.Image.Digest, Config: jail.ImageConfig{StopSignal: "SIGUSR1"},
	}
	service, store, jails, _ := newStopFixture(record)
	store.images.Images = []jail.Image{image}
	if _, err := service.Stop(context.Background(), "demo", StopOptions{Signal: "int"}); err != nil {
		t.Fatalf("explicit Stop error: %v", err)
	}
	if strings.Join(jails.execCommand, " ") != "/bin/kill -INT -1" ||
		store.events[0].Detail["signal"] != "SIGINT" {
		t.Errorf("explicit stop exec=%v event=%+v", jails.execCommand, store.events[0])
	}

	service, store, jails, _ = newStopFixture(record)
	store.images.Images = []jail.Image{image}
	if _, err := service.Stop(context.Background(), "demo", StopOptions{}); err != nil {
		t.Fatalf("record stop error: %v", err)
	}
	if strings.Join(jails.execCommand, " ") != "/bin/kill -QUIT -1" ||
		store.events[0].Detail["signal"] != "SIGQUIT" {
		t.Errorf("record stop exec=%v event=%+v", jails.execCommand, store.events[0])
	}

	record.StopSignal = ""
	service, store, jails, _ = newStopFixture(record)
	store.images.Images = []jail.Image{image}
	if _, err := service.Stop(context.Background(), "demo", StopOptions{}); err != nil {
		t.Fatalf("image stop error: %v", err)
	}
	if strings.Join(jails.execCommand, " ") != "/bin/kill -USR1 -1" {
		t.Errorf("image stop exec=%v", jails.execCommand)
	}

	record.Image = jail.ImageRef{Repository: "demo", Tag: "latest", Digest: record.Image.Digest}
	service, store, jails, _ = newStopFixture(record)
	store.images.Images = []jail.Image{image}
	if _, err := service.Stop(context.Background(), "demo", StopOptions{}); err != nil {
		t.Fatalf("repository stop error: %v", err)
	}
	if strings.Join(jails.execCommand, " ") != "/bin/kill -USR1 -1" {
		t.Errorf("repository stop exec=%v", jails.execCommand)
	}

	// Missing image metadata falls back to SIGTERM.
	record.Image = jail.ImageRef{Identity: "missing:latest@sha256:" + strings.Repeat("b", 64)}
	service, store, jails, _ = newStopFixture(record)
	if _, err := service.Stop(context.Background(), "demo", StopOptions{}); err != nil {
		t.Fatalf("missing image stop error: %v", err)
	}
	if strings.Join(jails.execCommand, " ") != "/bin/kill -TERM -1" {
		t.Errorf("missing image stop exec=%v", jails.execCommand)
	}

	// Invalid explicit, record, image and ambiguous or unreadable images fail before signalling.
	service, _, jails, _ = newStopFixture(record)
	if _, err := service.Stop(context.Background(), "demo", StopOptions{Signal: "bogus"}); !errors.Is(
		err,
		ErrInvalidOptions,
	) {
		t.Fatalf("invalid explicit error = %v", err)
	}
	if _, err := service.Stop(context.Background(), "demo", StopOptions{Timeout: -time.Second}); !errors.Is(
		err,
		ErrInvalidOptions,
	) {
		t.Fatalf("negative timeout error = %v", err)
	}
	invalidRecord := stopJail("a1b2c3d4e5", "demo", jail.StateRunning)
	invalidRecord.StopSignal = "BAD"
	service, _, jails, _ = newStopFixture(invalidRecord)
	if _, err := service.Stop(context.Background(), "demo", StopOptions{}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("invalid record signal error = %v", err)
	}
	record.Image = jail.ImageRef{Identity: image.Identity}
	badImage := image
	badImage.Config.StopSignal = "BAD"
	service, store, jails, _ = newStopFixture(record)
	store.images.Images = []jail.Image{badImage}
	if _, err := service.Stop(context.Background(), "demo", StopOptions{}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("invalid image signal error = %v", err)
	}
	second := image
	second.Identity = "demo:latest@sha256:" + strings.Repeat("c", 64)
	second.Digest = "sha256:" + strings.Repeat("c", 64)
	ambiguousRecord := stopJail("a1b2c3d4e5", "demo", jail.StateRunning)
	ambiguousRecord.Image = jail.ImageRef{Repository: "demo", Tag: "latest"}
	service, store, jails, _ = newStopFixture(ambiguousRecord)
	store.images.Images = []jail.Image{image, second}
	if _, err := service.Stop(context.Background(), "demo", StopOptions{}); err == nil {
		t.Fatal("ambiguous image accepted")
	}
	service, store, jails, _ = newStopFixture(record)
	store.loadImagesErr = errors.New("load")
	if _, err := service.Stop(context.Background(), "demo", StopOptions{}); !errors.Is(err, store.loadImagesErr) {
		t.Fatalf("load images error = %v", err)
	}
	if jails.execCalls != 0 {
		t.Errorf("invalid stop signalled jail %d times", jails.execCalls)
	}
}

func TestStopSignalExecutionErrorsAndRecordTimeout(t *testing.T) {
	boom := errors.New("exec failed")
	record := stopJail("a1b2c3d4e5", "demo", jail.StateRunning)
	record.StopTimeout = 1
	service, _, jails, _ := newStopFixture(record)
	service.pollInterval = time.Second
	now, sleep := stopClock(stopNow, time.Second)
	service.now = now
	service.sleep = sleep
	jails.listFunc = func(context.Context) ([]jail.Runtime, error) {
		return []jail.Runtime{{JID: 4, Name: "demo"}}, nil
	}
	jails.execResult = runner.Result{ExitCode: 1, Stderr: []byte("denied")}
	_, err := service.Stop(context.Background(), "demo", StopOptions{})
	if !errors.Is(err, ErrStopTimeout) || !strings.Contains(err.Error(), "denied") {
		t.Fatalf("stop signal stderr error = %v", err)
	}
	service, _, jails, _ = newStopFixture(record)
	jails.execResult = runner.Result{ExitCode: 2}
	service.pollInterval = time.Second
	now, sleep = stopClock(stopNow, time.Second)
	service.now = now
	service.sleep = sleep
	jails.listFunc = func(context.Context) ([]jail.Runtime, error) {
		return []jail.Runtime{{JID: 4, Name: "demo"}}, nil
	}
	if _, err := service.Stop(context.Background(), "demo", StopOptions{}); err == nil ||
		!strings.Contains(err.Error(), "exit status 2") {
		t.Fatalf("stop signal exit error = %v", err)
	}
	service, _, jails, _ = newStopFixture(record)
	jails.execErr = boom
	service.pollInterval = time.Second
	now, sleep = stopClock(stopNow, time.Second)
	service.now = now
	service.sleep = sleep
	jails.listFunc = func(context.Context) ([]jail.Runtime, error) {
		return []jail.Runtime{{JID: 4, Name: "demo"}}, nil
	}
	if _, err := service.Stop(context.Background(), "demo", StopOptions{}); !errors.Is(err, boom) {
		t.Fatalf("stop signal exec error = %v", err)
	}
}

func TestStopImageRefHelpers(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	cases := []struct {
		ref  jail.ImageRef
		want string
		ok   bool
	}{
		{jail.ImageRef{Identity: "a:b", Repository: "x", Tag: "y"}, "a:b", true},
		{jail.ImageRef{Repository: "demo", Tag: "latest", Digest: digest}, "demo:latest@" + digest, true},
		{jail.ImageRef{Repository: "demo", Tag: "latest"}, "demo:latest", true},
		{jail.ImageRef{Repository: "demo"}, "", false},
	}
	for _, testCase := range cases {
		got, ok := stopImageRef(testCase.ref)
		if got != testCase.want || ok != testCase.ok {
			t.Errorf("stopImageRef(%+v) = %q, %v; want %q, %v", testCase.ref, got, ok, testCase.want, testCase.ok)
		}
	}
}
