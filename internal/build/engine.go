package build

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/jailfile"
	"github.com/geo-gaussian/harry/internal/state"
	"github.com/geo-gaussian/harry/internal/zfs"
)

var buildIDPattern = regexp.MustCompile(`^[0-9a-f]{10}$`)
var buildIDRandRead = rand.Read

// Engine implements the Phase 2 build pipeline over injected seams.
type Engine struct {
	store            state.Store
	datasets         zfs.Manager
	reconciler       ReconcileService
	publisher        LayerPublisher
	buildJail        BuildJail
	workspace        WorkspaceService
	apply            ApplyService
	leases           AddressLeaser
	archiveHandler   ArchiveHandler
	fileOps          *fileOps
	newContextReader func(string, jailfile.Mode) (ContextReader, error)
	readFile         func(string) ([]byte, error)
	readDir          func(string) ([]os.DirEntry, error)
	getwd            func() (string, error)
	removeFile       func(string) error
	now              func() time.Time
	newID            func() (string, error)
	compareTrees     func(context.Context, string, string) (bool, error)
	resolverPath     string
}

// NewEngine returns a build engine over state, ZFS and jail seams.
func NewEngine(store state.Store, datasets zfs.Manager, reconciler ReconcileService, buildJail BuildJail) *Engine {
	return &Engine{
		store:          store,
		datasets:       datasets,
		reconciler:     reconciler,
		publisher:      newZFSLayerPublisher(datasets),
		buildJail:      buildJail,
		archiveHandler: NewArchiveHandler(),
		newContextReader: func(root string, mode jailfile.Mode) (ContextReader, error) {
			return NewContextReader(root, mode)
		},
		readFile:     os.ReadFile,
		readDir:      os.ReadDir,
		getwd:        os.Getwd,
		removeFile:   os.Remove,
		now:          time.Now,
		newID:        newBuildID,
		compareTrees: compareTreeContents,
		resolverPath: "/etc/resolv.conf",
	}
}

// WithAddressLeases configures an ephemeral build address allocator.
func (e *Engine) WithAddressLeases(leases AddressLeaser) *Engine {
	e.leases = leases
	return e
}

// WithWorkspace configures helper-backed working workspace preparation.
func (e *Engine) WithWorkspace(workspace WorkspaceService) *Engine {
	e.workspace = workspace
	return e
}

// WithApply configures helper-backed build filesystem mutations.
func (e *Engine) WithApply(apply ApplyService) *Engine {
	e.apply = apply
	return e
}

func newBuildID() (string, error) {
	buffer := make([]byte, 5)
	if _, err := buildIDRandRead(buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(buffer), nil
}

func usableMountpoint(value string) bool {
	return value != "" && value != "none" && value != "legacy" && filepath.IsAbs(value)
}

// Build implements Service.
func (e *Engine) Build(ctx context.Context, options Options) (Result, error) {
	if err := validateProgressMode(options.ProgressMode); err != nil {
		return Result{}, fmt.Errorf("build: %w", err)
	}
	if err := jailfile.ValidateFlags(options.StrictDocker, options.StrictBSD); err != nil {
		return Result{}, fmt.Errorf("build: %w", err)
	}
	repo, tag, err := normalizeBuildTag(options.Tag)
	if err != nil {
		return Result{}, err
	}
	if strings.TrimSpace(options.DatasetRoot) == "" || strings.TrimSpace(options.DataDir) == "" {
		return Result{}, fmt.Errorf("build requires a dataset root and data directory")
	}
	if options.ContextDir == "" {
		options.ContextDir = "."
	}
	if err := validateContextDir(options.ContextDir); err != nil {
		return Result{}, fmt.Errorf("build: %w", err)
	}
	if e.reconciler != nil {
		if _, err := e.reconciler.Reconcile(ctx); err != nil {
			return Result{}, fmt.Errorf("reconciling state: %w", err)
		}
	}
	unlock, err := e.store.Lock(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("locking state: %w", err)
	}
	defer func() { _ = unlock() }()
	planned, err := e.plan(ctx, options)
	if err != nil {
		return Result{}, err
	}
	if len(planned.steps) == 0 {
		return Result{}, fmt.Errorf("build file has no instructions after FROM")
	}
	return e.buildLocked(ctx, options, planned, repo, tag)
}

type buildSession struct {
	e                *Engine
	ctx              context.Context
	options          Options
	planned          plannedBuild
	repo             string
	tag              string
	id               string
	layerRoot        string
	workingDataset   string
	jailName         string
	configPath       string
	address          string
	record           jail.BuildRecord
	recordSaved      bool
	leaseAcquired    bool
	workingCreated   bool
	uncommittedLayer string
	jailActive       bool
	jailMountpoint   string
	imageSaved       bool
	previousImages   []jail.Image
	chain            []jail.Layer
	parentSnapshot   string
	warnings         []jailfile.Warning
	progress         *progressRenderer
	step             int
	total            int
}

func (e *Engine) buildLocked(
	ctx context.Context,
	options Options,
	planned plannedBuild,
	repo, tag string,
) (Result, error) {
	builds, err := e.store.LoadBuilds(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("loading builds: %w", err)
	}
	if len(builds.Builds) > 0 {
		return Result{}, fmt.Errorf("another build is already active: %s", builds.Builds[0].ID)
	}
	var layerRoot, buildRoot string
	if e.workspace != nil {
		layerRoot, buildRoot = buildDatasetRoots(options.DatasetRoot)
	} else {
		layerRoot, buildRoot, err = prepareBuildDatasets(ctx, e.datasets, options.DatasetRoot)
		if err != nil {
			return Result{}, err
		}
	}
	id, err := e.newID()
	if err != nil {
		return Result{}, fmt.Errorf("generating build id: %w", err)
	}
	if !buildIDPattern.MatchString(id) {
		return Result{}, fmt.Errorf("generated build id %q is invalid", id)
	}
	session := &buildSession{
		e: e, ctx: ctx, options: options, planned: planned, repo: repo, tag: tag, id: id,
		layerRoot: layerRoot, workingDataset: buildRoot + "/" + id,
		jailName: "hp-build-" + id, configPath: filepath.Join(options.DataDir, "build", id+".conf"),
		parentSnapshot: planned.base.Dataset + "@" + planned.base.Snapshot,
		warnings:       append([]jailfile.Warning(nil), planned.plan.Warnings...),
	}
	if e.leases != nil {
		address, err := e.leases.Acquire(ctx, id)
		if err != nil {
			return Result{}, fmt.Errorf("acquiring build address: %w", err)
		}
		session.address = address
		session.leaseAcquired = true
	}
	result, err := session.run()
	if err != nil {
		cleanupErr := session.cleanupFailure()
		if cleanupErr != nil {
			return Result{}, errors.Join(err, cleanupErr)
		}
		return Result{}, err
	}
	return result, nil
}
