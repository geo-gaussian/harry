package observe

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/lifecycle"
	"github.com/geo-gaussian/harry/internal/volume"
)

type fakeImagePruner struct {
	candidates []jail.Image
	planErr    error
	report     lifecycle.ImagePruneReport
	pruneErr   error
	planCalls  []lifecycle.ImagePruneOptions
	pruneCalls []lifecycle.ImagePruneOptions
	log        *[]string
}

func (f *fakeImagePruner) PlanPrune(_ context.Context, options lifecycle.ImagePruneOptions) ([]jail.Image, error) {
	f.planCalls = append(f.planCalls, options)
	if f.log != nil {
		*f.log = append(*f.log, "plan-image")
	}
	return append([]jail.Image(nil), f.candidates...), f.planErr
}

func (f *fakeImagePruner) Prune(
	_ context.Context,
	options lifecycle.ImagePruneOptions,
) (lifecycle.ImagePruneReport, error) {
	f.pruneCalls = append(f.pruneCalls, options)
	if f.log != nil {
		*f.log = append(*f.log, "prune-image")
	}
	return f.report, f.pruneErr
}

type fakeJailPruner struct {
	candidates []jail.Jail
	planErr    error
	report     lifecycle.PruneReport
	pruneErr   error
	planCalls  []lifecycle.PruneOptions
	pruneCalls []lifecycle.PruneOptions
	log        *[]string
}

func (f *fakeJailPruner) Plan(_ context.Context, options lifecycle.PruneOptions) ([]jail.Jail, error) {
	f.planCalls = append(f.planCalls, options)
	if f.log != nil {
		*f.log = append(*f.log, "plan-jail")
	}
	return append([]jail.Jail(nil), f.candidates...), f.planErr
}

func (f *fakeJailPruner) Prune(_ context.Context, options lifecycle.PruneOptions) (lifecycle.PruneReport, error) {
	f.pruneCalls = append(f.pruneCalls, options)
	if f.log != nil {
		*f.log = append(*f.log, "prune-jail")
	}
	return f.report, f.pruneErr
}

type fakeVolumePruner struct {
	candidates []jail.Volume
	planErr    error
	report     volume.PruneReport
	pruneErr   error
	planCalls  []volume.PruneOptions
	pruneCalls []volume.PruneOptions
	log        *[]string
}

func (f *fakeVolumePruner) PlanPrune(_ context.Context, options volume.PruneOptions) ([]jail.Volume, error) {
	f.planCalls = append(f.planCalls, options)
	if f.log != nil {
		*f.log = append(*f.log, "plan-volume")
	}
	return append([]jail.Volume(nil), f.candidates...), f.planErr
}

func (f *fakeVolumePruner) Prune(_ context.Context, options volume.PruneOptions) (volume.PruneReport, error) {
	f.pruneCalls = append(f.pruneCalls, options)
	if f.log != nil {
		*f.log = append(*f.log, "prune-volume")
	}
	return f.report, f.pruneErr
}

type fakePruneUsage struct {
	usages []DiskUsage
	errs   []error
	calls  int
}

func (f *fakePruneUsage) DiskUsage(context.Context) (DiskUsage, error) {
	index := f.calls
	f.calls++
	if index < len(f.errs) && f.errs[index] != nil {
		return DiskUsage{}, f.errs[index]
	}
	if index >= len(f.usages) {
		return DiskUsage{}, nil
	}
	return f.usages[index], nil
}

func pruneUsage(total int64) DiskUsage {
	return DiskUsage{
		Images:  UsageSection{Status: StatusAvailable, TotalBytes: total},
		Jails:   UsageSection{Status: StatusAvailable},
		Layers:  UsageSection{Status: StatusAvailable},
		Volumes: UsageSection{Status: StatusAvailable},
	}
}

func TestSystemPruneFilterAndUntilValidation(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	for _, valid := range []string{"", "until=24h", "until=2026-12-24T10:00:00Z",
		"until=2026-12-24T10:00:00.5Z", "until=2026-12-24", "label=env", "label=env=dev"} {
		if err := validateSystemPruneFilter(valid, now); err != nil {
			t.Errorf("validateSystemPruneFilter(%q) error: %v", valid, err)
		}
	}
	for _, invalid := range []string{
		" until=24h", "until=24h\n", "until", "=24h", "until=0s", "until=-1h",
		"until=bad", "label=", "label==dev", "name=demo",
	} {
		if err := validateSystemPruneFilter(invalid, now); !errors.Is(err, ErrInvalidOptions) {
			t.Errorf("validateSystemPruneFilter(%q) error = %v, want ErrInvalidOptions", invalid, err)
		}
	}
	for _, value := range []string{"24h", "2026-12-24", "2026-12-24T10:00:00Z"} {
		if _, err := parseSystemPruneUntil(value, now); err != nil {
			t.Errorf("parseSystemPruneUntil(%q) error: %v", value, err)
		}
	}
	for _, value := range []string{"0s", "-1h", "bad"} {
		if _, err := parseSystemPruneUntil(value, now); !errors.Is(err, ErrInvalidOptions) {
			t.Errorf("parseSystemPruneUntil(%q) error = %v", value, err)
		}
	}
}

func TestSystemPruneMeasure(t *testing.T) {
	ctx := context.Background()
	service := &SystemPruneService{}
	if _, ok := service.measure(ctx); ok {
		t.Fatal("nil usage reader reported measurements")
	}
	service.usage = &fakePruneUsage{errs: []error{errors.New("usage")}}
	if _, ok := service.measure(ctx); ok {
		t.Fatal("usage error reported measurements")
	}
	partial := pruneUsage(10)
	partial.Layers.Status = StatusPartial
	service.usage = &fakePruneUsage{usages: []DiskUsage{partial}}
	if _, ok := service.measure(ctx); ok {
		t.Fatal("partial usage reported measurements")
	}
	service.usage = &fakePruneUsage{usages: []DiskUsage{pruneUsage(2048)}}
	if total, ok := service.measure(ctx); !ok || total != 2048 {
		t.Fatalf("available usage = %d, %v; want 2048, true", total, ok)
	}
}

func TestSystemPrunePlansConfirmsAndExecutes(t *testing.T) {
	imageOptions := lifecycle.ImagePruneOptions{All: true, Filter: "label=role=web"}
	imageCandidate := jail.Image{
		Repository: "fallback", Tag: "latest", Dataset: "pool/images/fallback",
	}
	normalImage := jail.Image{Identity: "demo:latest@sha256:" + strings.Repeat("a", 64)}
	volumeCandidate := jail.Volume{Name: "alpha"}
	jailCandidate := jail.Jail{ID: "a1b2c3d4e5", Name: "old"}
	log := make([]string, 0)
	images := &fakeImagePruner{
		candidates: []jail.Image{normalImage, imageCandidate},
		report: lifecycle.ImagePruneReport{
			Removed: []jail.Image{normalImage}, Failed: []string{"bad-image"}, ReclaimedBytes: 10,
		}, log: &log,
	}
	volumes := &fakeVolumePruner{
		candidates: []jail.Volume{volumeCandidate},
		report:     volume.PruneReport{Removed: []jail.Volume{volumeCandidate}, Failed: []string{"bad-volume"}},
		log:        &log,
	}
	jails := &fakeJailPruner{
		candidates: []jail.Jail{jailCandidate},
		report:     lifecycle.PruneReport{Removed: []jail.Jail{jailCandidate}, Failed: []string{"bad-jail"}},
		log:        &log,
	}
	usage := &fakePruneUsage{usages: []DiskUsage{pruneUsage(1000), pruneUsage(400)}}
	service := NewSystemPrune(images, jails, volumes, usage)
	service.now = func() time.Time { return time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC) }
	var targets []PruneTarget
	report, err := service.Prune(context.Background(), PruneOptions{
		All: true, Volumes: true, Filter: "label=role=web", Interactive: true,
		Confirm: func(_ context.Context, selected []PruneTarget) (bool, error) {
			targets = append([]PruneTarget(nil), selected...)
			return true, nil
		},
	})
	if err != nil {
		t.Fatalf("Prune error: %v", err)
	}
	if len(targets) != 4 || targets[0] != (PruneTarget{Kind: PruneKindImage, Name: normalImage.Identity}) ||
		targets[1] != (PruneTarget{Kind: PruneKindImage, Name: "fallback:latest"}) ||
		targets[2] != (PruneTarget{Kind: PruneKindVolume, Name: "alpha"}) ||
		targets[3] != (PruneTarget{Kind: PruneKindJail, Name: "old"}) {
		t.Fatalf("confirmation targets = %+v", targets)
	}
	if len(images.planCalls) != 1 || images.planCalls[0].All != imageOptions.All ||
		images.planCalls[0].Filter != imageOptions.Filter ||
		len(volumes.planCalls) != 1 || volumes.planCalls[0].All ||
		volumes.planCalls[0].Filter != imageOptions.Filter ||
		len(jails.planCalls) != 1 || jails.planCalls[0].Filter != imageOptions.Filter {
		t.Fatalf("plan calls image=%+v volume=%+v jail=%+v", images.planCalls, volumes.planCalls, jails.planCalls)
	}
	if len(images.pruneCalls) != 1 || !images.pruneCalls[0].Force || images.pruneCalls[0].All != true ||
		images.pruneCalls[0].Filter != imageOptions.Filter ||
		len(volumes.pruneCalls) != 1 || !volumes.pruneCalls[0].Force || volumes.pruneCalls[0].All ||
		volumes.pruneCalls[0].Filter != imageOptions.Filter ||
		len(jails.pruneCalls) != 1 || !jails.pruneCalls[0].Force || jails.pruneCalls[0].Filter != imageOptions.Filter {
		t.Fatalf("prune calls image=%+v volume=%+v jail=%+v", images.pruneCalls, volumes.pruneCalls, jails.pruneCalls)
	}
	if !report.ReclaimedKnown || report.ReclaimedBytes != 600 || len(report.Images) != 1 ||
		len(report.Volumes) != 1 || len(report.Jails) != 1 ||
		strings.Join(report.Failed, ",") != "image:bad-image,volume:bad-volume,jail:bad-jail" {
		t.Fatalf("report = %+v", report)
	}
	if got := strings.Join(log, ","); got != "plan-image,plan-volume,plan-jail,prune-image,prune-volume,prune-jail" {
		t.Fatalf("call order = %s", got)
	}
}

func TestSystemPruneConfirmationDeclineAndValidation(t *testing.T) {
	images := &fakeImagePruner{candidates: []jail.Image{{Identity: "demo:latest"}}}
	jails := &fakeJailPruner{candidates: []jail.Jail{{ID: "a1b2c3d4e5", Name: "old"}}}
	volumes := &fakeVolumePruner{candidates: []jail.Volume{{Name: "alpha"}}}
	usage := &fakePruneUsage{}
	service := NewSystemPrune(images, jails, volumes, usage)
	ctx := context.Background()

	if _, err := service.Prune(ctx, PruneOptions{}); !errors.Is(err, ErrSystemPruneConfirmationRequired) {
		t.Fatalf("non-interactive error = %v", err)
	}
	if _, err := service.Prune(ctx, PruneOptions{Interactive: true}); !errors.Is(
		err,
		ErrSystemPruneConfirmationRequired,
	) {
		t.Fatalf("missing confirm error = %v", err)
	}
	if _, err := service.Prune(ctx, PruneOptions{Filter: "bad"}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("invalid filter error = %v", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := service.Prune(canceled, PruneOptions{Force: true}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled error = %v", err)
	}
	declined, err := service.Prune(ctx, PruneOptions{
		Interactive: true,
		Confirm:     func(context.Context, []PruneTarget) (bool, error) { return false, nil },
	})
	if err != nil || len(declined.Images)+len(declined.Jails)+len(declined.Volumes) != 0 ||
		len(images.pruneCalls) != 0 || usage.calls != 0 {
		t.Fatalf("decline report=%+v err=%v calls=%v usage=%d", declined, err, images.pruneCalls, usage.calls)
	}
	confirmErr := errors.New("confirm")
	if _, err := service.Prune(ctx, PruneOptions{
		Interactive: true,
		Confirm: func(context.Context, []PruneTarget) (bool, error) {
			return false, confirmErr
		},
	}); !errors.Is(err, confirmErr) || len(images.pruneCalls) != 0 {
		t.Fatalf("confirm error = %v", err)
	}

	empty := NewSystemPrune(&fakeImagePruner{}, &fakeJailPruner{}, &fakeVolumePruner{}, usage)
	confirmCalled := false
	report, err := empty.Prune(ctx, PruneOptions{
		Interactive: true,
		Confirm: func(context.Context, []PruneTarget) (bool, error) {
			confirmCalled = true
			return true, nil
		},
	})
	if err != nil || confirmCalled || report.ReclaimedKnown || usage.calls != 0 {
		t.Fatalf("empty report=%+v err=%v confirm=%v usage=%d", report, err, confirmCalled, usage.calls)
	}
}

func TestSystemPrunePlanErrorsAndOptionalVolumes(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("plan")
	usage := &fakePruneUsage{usages: []DiskUsage{pruneUsage(100), pruneUsage(100)}}
	for _, testCase := range []struct {
		name    string
		images  *fakeImagePruner
		volumes *fakeVolumePruner
		jails   *fakeJailPruner
		opts    PruneOptions
	}{
		{name: "image", images: &fakeImagePruner{planErr: boom}, jails: &fakeJailPruner{},
			volumes: &fakeVolumePruner{}, opts: PruneOptions{Force: true}},
		{name: "volume", images: &fakeImagePruner{}, volumes: &fakeVolumePruner{planErr: boom},
			jails: &fakeJailPruner{}, opts: PruneOptions{Force: true, Volumes: true}},
		{name: "jail", images: &fakeImagePruner{}, volumes: &fakeVolumePruner{},
			jails: &fakeJailPruner{planErr: boom}, opts: PruneOptions{Force: true}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			service := NewSystemPrune(testCase.images, testCase.jails, testCase.volumes, usage)
			if _, err := service.Prune(ctx, testCase.opts); !errors.Is(err, boom) {
				t.Fatalf("plan error = %v", err)
			}
			if len(testCase.images.pruneCalls) != 0 || len(testCase.jails.pruneCalls) != 0 ||
				len(testCase.volumes.pruneCalls) != 0 {
				t.Fatal("prune ran after a planning error")
			}
		})
	}

	images := &fakeImagePruner{}
	jails := &fakeJailPruner{}
	volumes := &fakeVolumePruner{}
	service := NewSystemPrune(images, jails, volumes, nil)
	if _, err := service.Prune(ctx, PruneOptions{Force: true}); err != nil {
		t.Fatalf("no-volume empty prune error: %v", err)
	}
	if len(volumes.planCalls) != 0 || len(volumes.pruneCalls) != 0 {
		t.Fatal("volume service called without --volumes")
	}
}

func TestSystemPrunePartialFailuresAndUnavailableReclaim(t *testing.T) {
	ctx := context.Background()
	imageErr := errors.New("image")
	volumeErr := errors.New("volume")
	jailErr := errors.New("jail")
	image := jail.Image{Identity: "demo:latest"}
	vol := jail.Volume{Name: "alpha"}
	record := jail.Jail{ID: "a1b2c3d4e5", Name: "old"}
	images := &fakeImagePruner{
		candidates: []jail.Image{image},
		report: lifecycle.ImagePruneReport{
			Removed:        []jail.Image{image},
			Failed:         []string{"bad-image"},
			ReclaimedBytes: 99,
		},
		pruneErr: imageErr,
	}
	volumes := &fakeVolumePruner{
		candidates: []jail.Volume{vol},
		report:     volume.PruneReport{Removed: []jail.Volume{vol}, Failed: []string{"bad-volume"}},
		pruneErr:   volumeErr,
	}
	jails := &fakeJailPruner{
		candidates: []jail.Jail{record},
		report:     lifecycle.PruneReport{Removed: []jail.Jail{record}, Failed: []string{"bad-jail"}},
		pruneErr:   jailErr,
	}
	usage := &fakePruneUsage{usages: []DiskUsage{pruneUsage(500), pruneUsage(200)}}
	service := NewSystemPrune(images, jails, volumes, usage)
	report, err := service.Prune(ctx, PruneOptions{Force: true, Volumes: true})
	if !errors.Is(err, imageErr) || !errors.Is(err, volumeErr) || !errors.Is(err, jailErr) {
		t.Fatalf("partial errors = %v", err)
	}
	if len(report.Images) != 1 || len(report.Volumes) != 1 || len(report.Jails) != 1 ||
		strings.Join(report.Failed, ",") != "image:bad-image,volume:bad-volume,jail:bad-jail" ||
		!report.ReclaimedKnown || report.ReclaimedBytes != 300 {
		t.Fatalf("partial report = %+v", report)
	}

	cases := []struct {
		name  string
		usage *fakePruneUsage
	}{
		{name: "before error", usage: &fakePruneUsage{errs: []error{errors.New("before")}}},
		{
			name:  "before partial",
			usage: &fakePruneUsage{usages: []DiskUsage{{Images: UsageSection{Status: StatusPartial}}}},
		},
		{name: "after error", usage: &fakePruneUsage{
			usages: []DiskUsage{pruneUsage(100)}, errs: []error{nil, errors.New("after")},
		}},
		{name: "after unavailable", usage: &fakePruneUsage{
			usages: []DiskUsage{pruneUsage(100), {Images: UsageSection{Status: StatusUnavailable}}},
		}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			img := &fakeImagePruner{
				candidates: []jail.Image{image},
				report:     lifecycle.ImagePruneReport{Removed: []jail.Image{image}},
			}
			svc := NewSystemPrune(img, &fakeJailPruner{}, &fakeVolumePruner{}, testCase.usage)
			got, err := svc.Prune(ctx, PruneOptions{Force: true})
			if err != nil || got.ReclaimedKnown || got.ReclaimedBytes != 0 {
				t.Fatalf("unavailable reclaim report=%+v err=%v", got, err)
			}
		})
	}
}
