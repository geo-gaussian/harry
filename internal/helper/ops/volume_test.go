package ops

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/volume"
	"github.com/geo-gaussian/harry/internal/zfs"
)

type fakeVolumeBackend struct {
	createParams   helper.VolumeCreateParams
	createExisting []jail.Volume
	createResult   jail.Volume
	createErr      error
	createHook     func() error

	destroyRecords []jail.Volume
	destroyErr     error
	destroyErrOn   map[string]error
	destroyHook    func()

	validatePeer   helper.PeerIdentity
	validateMounts []jail.Mount
	validateErr    error

	mountRoot   string
	mountMounts []jail.Mount
	mountErr    error

	unmountRoot   string
	unmountMounts []jail.Mount
	unmountErr    error
}

func (f *fakeVolumeBackend) Create(
	_ context.Context, params helper.VolumeCreateParams, existing []jail.Volume,
) (jail.Volume, error) {
	f.createParams, f.createExisting = params, existing
	if f.createHook != nil {
		if err := f.createHook(); err != nil {
			return jail.Volume{}, err
		}
	}
	return f.createResult, f.createErr
}

func (f *fakeVolumeBackend) Destroy(_ context.Context, record jail.Volume) error {
	f.destroyRecords = append(f.destroyRecords, record)
	if f.destroyHook != nil {
		f.destroyHook()
	}
	if err := f.destroyErrOn[record.Dataset]; err != nil {
		return err
	}
	return f.destroyErr
}

func (f *fakeVolumeBackend) ValidateMounts(
	_ context.Context, peer helper.PeerIdentity, mounts []jail.Mount,
) error {
	f.validatePeer, f.validateMounts = peer, mounts
	return f.validateErr
}

func (f *fakeVolumeBackend) Mount(_ context.Context, root string, mounts []jail.Mount) error {
	f.mountRoot, f.mountMounts = root, mounts
	return f.mountErr
}

func (f *fakeVolumeBackend) Unmount(_ context.Context, root string, mounts []jail.Mount) error {
	f.unmountRoot, f.unmountMounts = root, mounts
	return f.unmountErr
}

func volumeHandlerFixture(
	t *testing.T, backend volumeBackend,
) (*Registry, *Framework, string) {
	t.Helper()
	framework, _, dir := testFramework(t)
	framework.policy.Managed.Datasets = []string{"tank/harry"}
	registry, err := NewRegistry(framework)
	if err != nil {
		t.Fatal(err)
	}
	handler := &VolumeHandler{backend: backend}
	if err := handler.Register(registry); err != nil {
		t.Fatal(err)
	}
	return registry, framework, dir
}

func volumeDispatch(
	t *testing.T, registry *Registry, ctx context.Context, uid uint32, operation string, params any,
) (any, error) {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	return registry.Dispatch(ctx, helper.PeerIdentity{UID: uid, GID: 1001},
		registryRequest(operation, string(raw)))
}

func saveVolumeOwnership(t *testing.T, framework *Framework, records ...helper.OwnershipRecord) {
	t.Helper()
	file := helper.OwnershipFile{SchemaVersion: helper.HelperStateVersion, Records: records}
	if err := framework.State().SaveOwnership(file); err != nil {
		t.Fatal(err)
	}
}

func volumeOwnershipRecord(id, name string, owner uint32) helper.OwnershipRecord {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	return helper.OwnershipRecord{
		ID: id, Kind: "volume", Name: name, OwnerUID: owner, State: "active",
		CreatedAt: now, UpdatedAt: now,
	}
}

func TestVolumeHandlerConstructionAndRegistration(t *testing.T) {
	if _, err := NewVolumeHandler(nil); err == nil {
		t.Fatal("nil command runner accepted")
	}
	real, err := NewVolumeHandler(runner.NewFake())
	if err != nil || real == nil {
		t.Fatalf("NewVolumeHandler = %v, %v", real, err)
	}
	var nilHandler *VolumeHandler
	if err := nilHandler.Register(&Registry{}); err == nil {
		t.Fatal("nil handler registered")
	}
	if err := (&VolumeHandler{}).Register(&Registry{}); err == nil {
		t.Fatal("empty handler registered")
	}
	if err := real.Register(nil); err == nil {
		t.Fatal("handler registered on nil registry")
	}
	registry, _, _ := volumeHandlerFixture(t, &fakeVolumeBackend{})
	if err := (&VolumeHandler{backend: &fakeVolumeBackend{}}).Register(registry); err == nil {
		t.Fatal("duplicate volume handler registered")
	}
}

func TestVolumeHandlerCreate(t *testing.T) {
	ctx := context.Background()
	backend := &fakeVolumeBackend{
		createResult: jail.Volume{
			ID: "abcdef0123", Name: "data", Driver: "local",
			Dataset: "tank/harry/volumes/data", Mountpoint: "/tank/harry/volumes/data",
		},
	}
	registry, framework, _ := volumeHandlerFixture(t, backend)
	result, err := volumeDispatch(t, registry, ctx, 1000, "volume.create", helper.VolumeCreateParams{
		DatasetRoot: "tank/harry", Name: "data", Driver: "local",
	})
	if err != nil || result.(helper.VolumeResult).Volume.ID != "abcdef0123" ||
		backend.createParams.Name != "data" || len(backend.createExisting) != 0 {
		t.Fatalf("create = %+v, %v params=%+v", result, err, backend.createParams)
	}
	file, err := framework.State().LoadOwnership()
	if err != nil || len(file.Records) != 1 || file.Records[0].Kind != "volume" ||
		file.Records[0].OwnerUID != 1000 || file.Records[0].Name != "data" {
		t.Fatalf("ownership = %+v, %v", file, err)
	}
	backend.createResult = jail.Volume{
		ID: "0123456789", Name: "volume-0123456789", Driver: "local",
		Dataset:    "tank/harry/volumes/volume-0123456789",
		Mountpoint: "/tank/harry/volumes/volume-0123456789", Anonymous: true,
	}
	result, err = volumeDispatch(t, registry, ctx, 1000, "volume.create", helper.VolumeCreateParams{
		DatasetRoot: "tank/harry", Anonymous: true,
	})
	if err != nil || !result.(helper.VolumeResult).Volume.Anonymous ||
		len(backend.createExisting) != 1 || backend.createExisting[0].Name != "data" {
		t.Fatalf("anonymous create = %+v, %v existing=%+v", result, err, backend.createExisting)
	}
	backend.createResult = jail.Volume{
		ID: "ffffffffff", Name: "next", Dataset: "tank/harry/volumes/next",
		Mountpoint: "/tank/harry/volumes/next",
	}
	backend.createHook = func() error {
		backend.createResult = jail.Volume{ID: "ffffffffff", Name: "data", Dataset: "tank/harry/volumes/data"}
		return nil
	}
	if _, err := volumeDispatch(t, registry, ctx, 1000, "volume.create", helper.VolumeCreateParams{
		DatasetRoot: "tank/harry", Name: "data",
	}); errorCodeOf(err) != protocol.CodeConflict || len(backend.destroyRecords) == 0 {
		t.Fatalf("duplicate ownership create = %v destroys=%+v", err, backend.destroyRecords)
	}
	backend.createHook = nil
	backend.createResult = jail.Volume{ID: "bad", Name: "bad"}
	if _, err := volumeDispatch(t, registry, ctx, 1000, "volume.create", helper.VolumeCreateParams{
		DatasetRoot: "tank/harry", Name: "bad",
	}); errorCodeOf(err) != protocol.CodeInvalidArgument || len(backend.destroyRecords) < 2 {
		t.Fatalf("invalid ownership create = %v", err)
	}
	backend.createResult = jail.Volume{ID: "aaaaaaaaaa", Name: "other"}
	backend.createErr = volume.ErrAlreadyExists
	if _, err := volumeDispatch(t, registry, ctx, 1000, "volume.create", helper.VolumeCreateParams{
		DatasetRoot: "tank/harry", Name: "other",
	}); errorCodeOf(err) != protocol.CodeConflict {
		t.Fatalf("backend create error = %v", err)
	}
	backend.createErr = nil
	invalid := []struct {
		params helper.VolumeCreateParams
		code   protocol.ErrorCode
	}{
		{helper.VolumeCreateParams{DatasetRoot: "outside", Name: "x"}, protocol.CodeUnauthorized},
		{helper.VolumeCreateParams{DatasetRoot: "tank/harry", Anonymous: true, Name: "x"},
			protocol.CodeInvalidArgument},
		{helper.VolumeCreateParams{DatasetRoot: "tank/harry", Name: "bad name"},
			protocol.CodeInvalidArgument},
	}
	for _, tc := range invalid {
		if _, err := volumeDispatch(t, registry, ctx, 1000, "volume.create", tc.params); errorCodeOf(
			err,
		) != tc.code {
			t.Fatalf("invalid create %+v = %v", tc.params, err)
		}
	}
	if _, err := registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000},
		registryRequest("volume.create", `{"extra":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
		t.Fatalf("create decode error = %v", err)
	}
	corruptRegistry, corruptFramework, corruptDir := volumeHandlerFixture(t, backend)
	if err := os.WriteFile(filepath.Join(corruptDir, helper.OwnershipFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := volumeDispatch(t, corruptRegistry, ctx, 1000, "volume.create", helper.VolumeCreateParams{
		DatasetRoot: "tank/harry", Name: "x",
	}); err == nil {
		t.Fatal("corrupt ownership create succeeded")
	}
	if _, err := volumeDispatch(t, corruptRegistry, ctx, 1000, "volume.remove", helper.VolumeRemoveParams{
		DatasetRoot: "tank/harry", Ref: "data",
	}); err == nil {
		t.Fatal("corrupt ownership remove succeeded")
	}
	_ = corruptFramework
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := volumeDispatch(t, registry, canceled, 1000, "volume.create", helper.VolumeCreateParams{
		DatasetRoot: "tank/harry", Name: "x",
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled create = %v", err)
	}
}

func TestVolumeHandlerRemoveAndPrune(t *testing.T) {
	ctx := context.Background()
	backend := &fakeVolumeBackend{}
	registry, framework, dir := volumeHandlerFixture(t, backend)
	saveVolumeOwnership(t, framework,
		helper.OwnershipRecord{ID: "aaaaaaaaaa", Kind: "jail", Name: "demo", OwnerUID: 1000,
			State: "active", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()},
		volumeOwnershipRecord("abcdef0123", "data", 1000),
		volumeOwnershipRecord("1234567890", "other", 2000),
	)
	result, err := volumeDispatch(t, registry, ctx, 1000, "volume.remove", helper.VolumeRemoveParams{
		DatasetRoot: "tank/harry", Ref: "data",
	})
	if err != nil || result.(helper.VolumeResult).Volume.Name != "data" ||
		result.(helper.VolumeResult).Volume.Dataset != "tank/harry/volumes/data" ||
		len(backend.destroyRecords) != 1 {
		t.Fatalf("remove = %+v, %v destroys=%+v", result, err, backend.destroyRecords)
	}
	file, err := framework.State().LoadOwnership()
	if err != nil || len(file.Records) != 2 {
		t.Fatalf("ownership after remove = %+v, %v", file, err)
	}
	if _, err := volumeDispatch(t, registry, ctx, 1000, "volume.remove", helper.VolumeRemoveParams{
		DatasetRoot: "tank/harry", Ref: "other",
	}); errorCodeOf(err) != protocol.CodeNotOwner {
		t.Fatalf("foreign remove = %v", err)
	}
	if _, err := volumeDispatch(t, registry, ctx, 1000, "volume.remove", helper.VolumeRemoveParams{
		DatasetRoot: "tank/harry", Ref: "missing",
	}); errorCodeOf(err) != protocol.CodeNotFound {
		t.Fatalf("missing remove = %v", err)
	}
	invalidRemove := []struct {
		params helper.VolumeRemoveParams
		code   protocol.ErrorCode
	}{
		{helper.VolumeRemoveParams{DatasetRoot: "outside", Ref: "data"}, protocol.CodeUnauthorized},
		{helper.VolumeRemoveParams{DatasetRoot: "tank/harry", Ref: ""}, protocol.CodeInvalidArgument},
		{helper.VolumeRemoveParams{DatasetRoot: "tank/harry", ID: "bad", Ref: "data"},
			protocol.CodeInvalidArgument},
	}
	for _, tc := range invalidRemove {
		if _, err := volumeDispatch(t, registry, ctx, 1000, "volume.remove", tc.params); errorCodeOf(
			err,
		) != tc.code {
			t.Fatalf("invalid remove %+v = %v", tc.params, err)
		}
	}
	if _, err := registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000},
		registryRequest("volume.remove", `{"extra":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
		t.Fatalf("remove decode error = %v", err)
	}
	// Destroy failure retains ownership.
	saveVolumeOwnership(t, framework, volumeOwnershipRecord("abcdef0123", "data", 1000))
	backend.destroyErr = errors.New("destroy failed")
	if _, err := volumeDispatch(t, registry, ctx, 1000, "volume.remove", helper.VolumeRemoveParams{
		DatasetRoot: "tank/harry", ID: "abcdef0123", Ref: "data",
	}); err == nil {
		t.Fatal("remove ignored destroy error")
	}
	backend.destroyErr = nil
	// Ownership update failure after destroy is returned.
	backend.destroyHook = func() {
		_ = os.WriteFile(filepath.Join(dir, helper.OwnershipFileName), []byte("{"), 0o600)
	}
	backend.destroyRecords = nil
	if _, err := volumeDispatch(t, registry, ctx, 1000, "volume.remove", helper.VolumeRemoveParams{
		DatasetRoot: "tank/harry", Ref: "data",
	}); err == nil {
		t.Fatal("remove ignored ownership update error")
	}
	backend.destroyHook = nil
	// Long volume names still validate as ownership records but cannot encode.
	saveVolumeOwnership(t, framework, volumeOwnershipRecord("abcdef0123", strings.Repeat("a", 250), 1000))
	if _, err := volumeDispatch(t, registry, ctx, 1000, "volume.remove", helper.VolumeRemoveParams{
		DatasetRoot: "tank/harry", Ref: strings.Repeat("a", 250),
	}); errorCodeOf(err) != protocol.CodeInvalidArgument {
		t.Fatalf("long-name remove = %v", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := volumeDispatch(t, registry, canceled, 1000, "volume.remove", helper.VolumeRemoveParams{
		DatasetRoot: "tank/harry", Ref: "data",
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled remove = %v", err)
	}

	// Prune removes valid references and reports failures without aborting.
	saveVolumeOwnership(t, framework,
		volumeOwnershipRecord("abcdef0123", "data", 1000),
		volumeOwnershipRecord("1234567890", "other", 1000),
	)
	backend.destroyErrOn = map[string]error{
		"tank/harry/volumes/other": errors.New("boom"),
	}
	result, err = volumeDispatch(t, registry, ctx, 1000, "volume.prune", helper.VolumePruneParams{
		DatasetRoot: "tank/harry", Refs: []string{"data", "other"},
	})
	prune := result.(helper.VolumePruneResult)
	if err != nil || len(prune.Removed) != 1 || len(prune.Failed) != 1 || prune.Failed[0] != "other" {
		t.Fatalf("prune partial = %+v, %v", result, err)
	}
	backend.destroyErrOn = nil
	invalidPrune := []struct {
		params helper.VolumePruneParams
		code   protocol.ErrorCode
	}{
		{helper.VolumePruneParams{DatasetRoot: "outside", Refs: []string{"x"}},
			protocol.CodeUnauthorized},
		{helper.VolumePruneParams{DatasetRoot: "tank/harry"}, protocol.CodeInvalidArgument},
		{helper.VolumePruneParams{DatasetRoot: "tank/harry", Refs: []string{" x"}},
			protocol.CodeInvalidArgument},
	}
	for _, tc := range invalidPrune {
		if _, err := volumeDispatch(t, registry, ctx, 1000, "volume.prune", tc.params); errorCodeOf(
			err,
		) != tc.code {
			t.Fatalf("invalid prune %+v = %v", tc.params, err)
		}
	}
	if _, err := registry.Dispatch(ctx, helper.PeerIdentity{UID: 1000},
		registryRequest("volume.prune", `{"extra":true}`)); errorCodeOf(err) != protocol.CodeUnknownField {
		t.Fatalf("prune decode error = %v", err)
	}
	if _, err := volumeDispatch(t, registry, canceled, 1000, "volume.prune", helper.VolumePruneParams{
		DatasetRoot: "tank/harry", Refs: []string{"data"},
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled prune = %v", err)
	}
}

func TestVolumeHandlerHelpersAndErrors(t *testing.T) {
	if _, _, err := volumeDatasetPaths("tank/harry", ""); !errors.Is(err, volume.ErrInvalidOptions) {
		t.Fatalf("empty volume path = %v", err)
	}
	if _, err := volumeRecordFromOwnership("tank/harry", volumeOwnershipRecord("abcdef0123", "", 1000)); !errors.Is(
		err, volume.ErrInvalidOptions,
	) {
		t.Fatalf("empty ownership record path = %v", err)
	}
	file := helper.OwnershipFile{Records: []helper.OwnershipRecord{
		volumeOwnershipRecord("aaaaaaaaaa", "alpha", 1000),
		volumeOwnershipRecord("bbbbbbbbbb", "beta", 1000),
	}}
	if findVolumeRecord(&file, "bbbbbbbbbb", "") != 1 ||
		findVolumeRecord(&file, "", "beta") != 1 ||
		findVolumeRecord(&file, "bbbbbbbbbb", "beta") != 1 ||
		findVolumeRecord(&file, "cccccccccc", "") != -1 ||
		findVolumeRecord(&file, "", "missing") != -1 ||
		findVolumeRecord(&file, "aaaaaaaaaa", "beta") != -1 {
		t.Fatal("findVolumeRecord mismatch")
	}
	if _, err := withVolumeLock(context.Background(), nil, []string{"x"}, func() (any, error) {
		return nil, nil
	}); err == nil {
		t.Fatal("nil call lock accepted")
	}
	if _, err := withVolumeLock(context.Background(), &Call{}, []string{"x"}, func() (any, error) {
		return nil, nil
	}); err == nil {
		t.Fatal("frameworkless call lock accepted")
	}
	if _, err := withVolumeLock(context.Background(), &Call{Framework: &Framework{}}, []string{"x"},
		func() (any, error) { return "ok", nil }); err == nil {
		t.Fatal("lock without configured locks succeeded")
	}
	if err := volumeOperationError(nil); err != nil {
		t.Fatalf("nil volume error = %v", err)
	}
	detail := protocol.ErrorDetail{Code: protocol.CodeConflict, Message: "detail"}
	if got := volumeOperationError(detail); got != detail {
		t.Fatalf("detail passthrough = %v", got)
	}
	for _, err := range []error{context.Canceled, context.DeadlineExceeded} {
		if got := volumeOperationError(err); !errors.Is(got, err) {
			t.Fatalf("context map %v = %v", err, got)
		}
	}
	for _, tc := range []struct {
		err  error
		code protocol.ErrorCode
	}{
		{volume.ErrInvalidOptions, protocol.CodeInvalidArgument},
		{volume.ErrInvalidMount, protocol.CodeInvalidArgument},
		{volume.ErrAmbiguous, protocol.CodeInvalidArgument},
		{volume.ErrPruneConfirmationRequired, protocol.CodeInvalidArgument},
		{volume.ErrAlreadyExists, protocol.CodeConflict},
		{volume.ErrStorageExists, protocol.CodeConflict},
		{volume.ErrInUse, protocol.CodeConflict},
		{volume.ErrNotFound, protocol.CodeNotFound},
		{volume.ErrPermission, protocol.CodeUnauthorized},
		{volume.ErrUnavailable, protocol.CodeUnavailable},
		{zfs.ErrNotFound, protocol.CodeNotFound},
		{zfs.ErrExists, protocol.CodeConflict},
		{zfs.ErrBusy, protocol.CodeBusy},
		{zfs.ErrPermission, protocol.CodeUnauthorized},
		{errors.New("plain"), protocol.CodeInternal},
	} {
		if got := volumeOperationError(tc.err); errorCodeOf(got) != tc.code {
			t.Fatalf("map %v = %v, want %s", tc.err, got, tc.code)
		}
	}
}
