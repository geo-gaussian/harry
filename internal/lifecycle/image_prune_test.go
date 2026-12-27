package lifecycle

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/state"
)

func imagePruneNow() time.Time { return time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC) }

func imagePruneRecord(ref, dataset string, created time.Time, labels map[string]string) jail.Image {
	record := testImage(ref, dataset)
	record.CreatedAt = created
	record.Config.Labels = labels
	return record
}

func newImagePruneFixture(images []jail.Image, layers []jail.Layer, jails []jail.Jail,
	datasets *fakeRunZFS) (*ImagesService, *fakeRunStore) {
	store := &fakeRunStore{images: state.ImagesFile{
		SchemaVersion: state.ImagesSchemaVersion, Images: images, Layers: layers,
	}}
	service := NewImages(store, datasets, &stubReconciler{records: jails})
	service.now = imagePruneNow
	return service, store
}

func TestParseImagePruneFilterAndSelection(t *testing.T) {
	now := imagePruneNow()
	for _, testCase := range []struct {
		input string
		want  imagePruneFilter
	}{
		{"", imagePruneFilter{}},
		{"dangling=true", imagePruneFilter{dangling: "true"}},
		{"dangling=false", imagePruneFilter{dangling: "false"}},
		{"until=1h", imagePruneFilter{hasUntil: true, until: now.Add(-time.Hour)}},
		{"label=role", imagePruneFilter{hasLabel: true, labelKey: "role"}},
		{"label=role=web", imagePruneFilter{hasLabel: true, labelKey: "role", labelValue: "web", hasLabelValue: true}},
	} {
		got, err := parseImagePruneFilter(testCase.input, now)
		if err != nil || got != testCase.want {
			t.Errorf("parseImagePruneFilter(%q) = %+v, %v; want %+v", testCase.input, got, err, testCase.want)
		}
	}
	for _, input := range []string{
		" dangling=true", "dangling=true\n", "dangling", "=true", "dangling=yes",
		"until=bad", "until=0s", "until=-1h", "label=", "label==web", "name=demo",
	} {
		if _, err := parseImagePruneFilter(input, now); !errors.Is(err, ErrInvalidOptions) {
			t.Errorf("parseImagePruneFilter(%q) error = %v, want ErrInvalidOptions", input, err)
		}
	}

	old := now.Add(-2 * time.Hour)
	recent := now.Add(-30 * time.Minute)
	baseDigest := "sha256:" + testDigestA
	base := imagePruneRecord("base:latest@"+baseDigest, "pool/images/base", old,
		map[string]string{"role": "base"})
	used := imagePruneRecord("used:latest@sha256:"+testDigestB, "pool/images/used", old, nil)
	dangling := jail.Image{
		Identity: "dangling-image", Dataset: "pool/images/dangling", CreatedAt: old,
		Labels: map[string]string{"role": "legacy"},
	}
	unused := imagePruneRecord("unused:latest@sha256:"+strings.Repeat("c", 64),
		"pool/images/unused", old, map[string]string{"role": "web"})
	recentImage := imagePruneRecord("recent:latest@sha256:"+strings.Repeat("d", 64),
		"pool/images/recent", recent, map[string]string{"role": "web"})
	childDigest := "sha256:" + strings.Repeat("e", 64)
	child := jail.Image{
		Identity: "child:latest@" + childDigest, Repository: "child", Tag: "latest",
		Digest: childDigest, Kind: jail.ImageBuilt, BaseImage: baseDigest,
		Dataset: "pool/layers/child", CreatedAt: old,
	}
	records := []jail.Image{child, recentImage, unused, dangling, used, base}
	jails := []jail.Jail{{ID: "a1b2c3d4e5", Name: "web", Image: jail.ImageRef{Identity: used.Identity}}}
	file := state.ImagesFile{SchemaVersion: state.ImagesSchemaVersion, Images: records}
	identities := func(records []jail.Image) string {
		names := make([]string, 0, len(records))
		for _, record := range records {
			names = append(names, record.Identity)
		}
		return strings.Join(names, ",")
	}
	cases := []struct {
		name   string
		all    bool
		filter string
		want   string
	}{
		{name: "default dangling", want: "dangling-image"},
		{
			name: "all unused",
			all:  true,
			want: "child:latest@" + childDigest + ",dangling-image,recent:latest@sha256:" + strings.Repeat(
				"d",
				64,
			) + ",unused:latest@sha256:" + strings.Repeat(
				"c",
				64,
			),
		},
		{name: "dangling filter true", filter: "dangling=true", want: "dangling-image"},
		{
			name:   "dangling filter false",
			all:    true,
			filter: "dangling=false",
			want: "child:latest@" + childDigest + ",recent:latest@sha256:" + strings.Repeat(
				"d",
				64,
			) + ",unused:latest@sha256:" + strings.Repeat(
				"c",
				64,
			),
		},
		{
			name:   "until",
			all:    true,
			filter: "until=1h",
			want:   "child:latest@" + childDigest + ",dangling-image,unused:latest@sha256:" + strings.Repeat("c", 64),
		},
		{
			name:   "label key",
			all:    true,
			filter: "label=role",
			want: "dangling-image,recent:latest@sha256:" + strings.Repeat(
				"d",
				64,
			) + ",unused:latest@sha256:" + strings.Repeat(
				"c",
				64,
			),
		},
		{
			name:   "label value",
			all:    true,
			filter: "label=role=web",
			want:   "recent:latest@sha256:" + strings.Repeat("d", 64) + ",unused:latest@sha256:" + strings.Repeat("c", 64),
		},
		{name: "label missing", all: true, filter: "label=missing", want: ""},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			filter, err := parseImagePruneFilter(testCase.filter, now)
			if err != nil {
				t.Fatal(err)
			}
			selected := selectPruneImages(file, jails, testCase.all, filter)
			if got := identities(selected); got != testCase.want {
				t.Errorf("selected = %q, want %q", got, testCase.want)
			}
		})
	}
}

func TestImagePrunePlanAndValidationErrors(t *testing.T) {
	now := imagePruneNow()
	unused := imagePruneRecord("unused:latest@sha256:"+testDigestA, "pool/images/unused", now.Add(-time.Hour), nil)
	service, _ := newImagePruneFixture([]jail.Image{unused}, nil, nil, &fakeRunZFS{})

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.PlanPrune(canceled, ImagePruneOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled PlanPrune error = %v", err)
	}
	if _, err := service.PlanPrune(context.Background(), ImagePruneOptions{Filter: "bad"}); !errors.Is(
		err,
		ErrInvalidOptions,
	) {
		t.Errorf("invalid filter PlanPrune error = %v", err)
	}
	selected, err := service.PlanPrune(context.Background(), ImagePruneOptions{All: true})
	if err != nil || len(selected) != 1 || selected[0].Identity != unused.Identity {
		t.Fatalf("PlanPrune = %+v, %v", selected, err)
	}
	boom := errors.New("boom")
	reconcile := NewImages(&fakeRunStore{}, &fakeRunZFS{}, &stubReconciler{err: boom})
	reconcile.now = imagePruneNow
	if _, err := reconcile.PlanPrune(context.Background(), ImagePruneOptions{}); !errors.Is(err, boom) {
		t.Errorf("PlanPrune reconcile error = %v", err)
	}
	load := NewImages(&fakeRunStore{loadImagesErr: boom}, &fakeRunZFS{}, &stubReconciler{})
	load.now = imagePruneNow
	if _, err := load.PlanPrune(context.Background(), ImagePruneOptions{}); !errors.Is(err, boom) {
		t.Errorf("PlanPrune load error = %v", err)
	}
}

func TestImagePruneConfirmationAndRemoval(t *testing.T) {
	now := imagePruneNow()
	dangling := jail.Image{
		Identity: "dangling-image", Dataset: "pool/images/dangling", CreatedAt: now.Add(-time.Hour),
	}
	datasets := &fakeRunZFS{properties: map[string]string{"pool/images/dangling|used": "2048"}}
	service, store := newImagePruneFixture([]jail.Image{dangling}, nil, nil, datasets)
	if _, err := service.Prune(context.Background(), ImagePruneOptions{}); !errors.Is(
		err,
		ErrImagePruneConfirmationRequired,
	) {
		t.Fatalf("non-interactive prune error = %v", err)
	}
	if _, err := service.Prune(context.Background(), ImagePruneOptions{Interactive: true}); !errors.Is(
		err,
		ErrImagePruneConfirmationRequired,
	) {
		t.Fatalf("missing confirm error = %v", err)
	}
	if _, err := service.Prune(context.Background(), ImagePruneOptions{
		Interactive: true,
		Confirm:     func(context.Context, []jail.Image) (bool, error) { return false, nil },
	}); err != nil || len(datasets.destroyed) != 0 || store.imagesSaves != 0 {
		t.Fatalf("declined prune err=%v destroyed=%v saves=%d", err, datasets.destroyed, store.imagesSaves)
	}
	boom := errors.New("confirm")
	if _, err := service.Prune(context.Background(), ImagePruneOptions{
		Interactive: true,
		Confirm:     func(context.Context, []jail.Image) (bool, error) { return false, boom },
	}); !errors.Is(err, boom) || len(datasets.destroyed) != 0 {
		t.Fatalf("confirm error = %v destroyed=%v", err, datasets.destroyed)
	}
	var confirmed []jail.Image
	report, err := service.Prune(context.Background(), ImagePruneOptions{
		Interactive: true,
		Confirm: func(_ context.Context, targets []jail.Image) (bool, error) {
			confirmed = append([]jail.Image(nil), targets...)
			return true, nil
		},
	})
	if err != nil || len(report.Removed) != 1 || report.Removed[0].Identity != dangling.Identity ||
		report.Failed != nil || report.ReclaimedBytes != 2048 || len(confirmed) != 1 ||
		len(datasets.destroyed) != 1 || datasets.destroyed[0] != dangling.Dataset ||
		len(store.events) != 1 || store.events[0].Action != "image.prune" ||
		store.events[0].Subject != dangling.Identity {
		t.Fatalf("confirmed prune report=%+v err=%v confirmed=%v destroyed=%v events=%+v",
			report, err, confirmed, datasets.destroyed, store.events)
	}

	service, _ = newImagePruneFixture([]jail.Image{dangling}, nil, nil, &fakeRunZFS{})
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.Prune(canceled, ImagePruneOptions{Force: true}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled prune error = %v", err)
	}
	if _, err := service.Prune(context.Background(), ImagePruneOptions{Filter: "bad"}); !errors.Is(
		err,
		ErrInvalidOptions,
	) {
		t.Fatalf("invalid filter prune error = %v", err)
	}
	empty := jail.Image{
		Identity:   "tagged:latest@sha256:" + testDigestA,
		Repository: "tagged",
		Tag:        "latest",
		Digest:     "sha256:" + testDigestA,
	}
	service, _ = newImagePruneFixture([]jail.Image{empty}, nil, nil, &fakeRunZFS{})
	confirmCalled := false
	report, err = service.Prune(context.Background(), ImagePruneOptions{
		Interactive: true,
		Confirm: func(context.Context, []jail.Image) (bool, error) {
			confirmCalled = true
			return true, nil
		},
	})
	if err != nil || len(report.Removed) != 0 || confirmCalled {
		t.Fatalf("no-candidate prune report=%+v err=%v confirm=%v", report, err, confirmCalled)
	}
}

func TestImagePrunePartialFailureAndReclaim(t *testing.T) {
	now := imagePruneNow()
	first := imagePruneRecord("aaa:latest@sha256:"+testDigestA, "pool/images/first", now.Add(-time.Hour), nil)
	second := imagePruneRecord("bbb:latest@sha256:"+testDigestB, "pool/images/second", now.Add(-time.Hour), nil)
	boom := errors.New("destroy first")
	datasets := &fakeRunZFS{
		properties: map[string]string{
			"pool/images/first|used": "1024", "pool/images/second|used": "4096",
		},
		destroyFunc: func(_ context.Context, dataset string, _ bool) error {
			if dataset == first.Dataset {
				return boom
			}
			return nil
		},
	}
	service, store := newImagePruneFixture([]jail.Image{second, first}, nil, nil, datasets)
	report, err := service.Prune(context.Background(), ImagePruneOptions{All: true, Force: true})
	if !errors.Is(err, boom) || len(report.Removed) != 1 || len(report.Failed) != 1 ||
		report.Failed[0] != first.Identity || report.ReclaimedBytes != 4096 ||
		len(store.events) != 1 || store.events[0].Subject != second.Identity {
		t.Fatalf("partial prune report=%+v err=%v events=%+v", report, err, store.events)
	}
	load := NewImages(&fakeRunStore{loadImagesErr: boom}, &fakeRunZFS{}, &stubReconciler{})
	load.now = imagePruneNow
	if _, err := load.Prune(context.Background(), ImagePruneOptions{Force: true}); !errors.Is(err, boom) {
		t.Fatalf("load error prune = %v", err)
	}
}

func TestImageReclaimMeasurements(t *testing.T) {
	now := imagePruneNow()
	ctx := context.Background()
	pulledA := imagePruneRecord("one:latest@sha256:"+testDigestA, "pool/images/one", now, nil)
	sameDigest := imagePruneRecord("two:latest@sha256:"+testDigestA, "pool/images/two", now, nil)
	service, _ := newImagePruneFixture([]jail.Image{pulledA, sameDigest}, nil, nil, &fakeRunZFS{})
	if got := service.imageReclaim(ctx, pulledA.Identity); got != 0 {
		t.Errorf("shared digest reclaim = %d, want 0", got)
	}
	if got := service.imageReclaim(ctx, "missing"); got != 0 {
		t.Errorf("missing reclaim = %d, want 0", got)
	}
	loadErr := NewImages(&fakeRunStore{loadImagesErr: errors.New("load")}, &fakeRunZFS{}, &stubReconciler{})
	loadErr.now = imagePruneNow
	if got := loadErr.imageReclaim(ctx, pulledA.Identity); got != 0 {
		t.Errorf("load error reclaim = %d, want 0", got)
	}

	layerOne := "sha256:" + strings.Repeat("1", 64)
	layerTwo := "sha256:" + strings.Repeat("2", 64)
	built := jail.Image{
		Identity: "built:latest@" + layerTwo, Repository: "built", Tag: "latest",
		Digest: layerTwo, Kind: jail.ImageBuilt, BaseImage: "sha256:base",
		Layers: []string{layerOne, layerTwo}, Dataset: "pool/layers/two",
	}
	layers := []jail.Layer{
		{Identity: layerOne, Dataset: "pool/layers/one"},
		{Identity: layerTwo, Dataset: "pool/layers/two"},
	}
	builtService, _ := newImagePruneFixture([]jail.Image{built}, layers, nil, &fakeRunZFS{
		properties: map[string]string{"pool/layers/one|used": "100", "pool/layers/two|used": "234"},
	})
	if got := builtService.imageReclaim(ctx, built.Identity); got != 334 {
		t.Errorf("built reclaim = %d, want 334", got)
	}
	brokenService, _ := newImagePruneFixture([]jail.Image{built}, layers[:1], nil, &fakeRunZFS{})
	if got := brokenService.imageReclaim(ctx, built.Identity); got != 0 {
		t.Errorf("broken built reclaim = %d, want 0", got)
	}

	emptyDataset := imagePruneRecord("empty:latest@sha256:"+testDigestB, "", now, nil)
	emptyService, _ := newImagePruneFixture([]jail.Image{emptyDataset}, nil, nil, &fakeRunZFS{})
	if got := emptyService.imageReclaim(ctx, emptyDataset.Identity); got != 0 {
		t.Errorf("empty dataset reclaim = %d, want 0", got)
	}
	if got := emptyService.datasetUsed(ctx, ""); got != 0 {
		t.Errorf("empty datasetUsed = %d, want 0", got)
	}
	noZFS := NewImages(&fakeRunStore{}, nil, &stubReconciler{})
	if got := noZFS.datasetUsed(ctx, "pool/dataset"); got != 0 {
		t.Errorf("nil zfs datasetUsed = %d, want 0", got)
	}
	for _, testCase := range []struct {
		name  string
		value string
		errAt string
		want  int64
	}{
		{name: "valid", value: " 512\n", want: 512},
		{name: "property error", errAt: "pool/dataset|used", want: 0},
		{name: "invalid", value: "bad", want: 0},
		{name: "negative", value: "-1", want: 0},
	} {
		zfsFixture := &fakeRunZFS{getErrAt: testCase.errAt, getErr: errors.New("zfs")}
		if testCase.value != "" {
			zfsFixture.properties = map[string]string{"pool/dataset|used": testCase.value}
		}
		measure := NewImages(&fakeRunStore{}, zfsFixture, &stubReconciler{})
		if got := measure.datasetUsed(ctx, "pool/dataset"); got != testCase.want {
			t.Errorf("%s datasetUsed = %d, want %d", testCase.name, got, testCase.want)
		}
	}
}
