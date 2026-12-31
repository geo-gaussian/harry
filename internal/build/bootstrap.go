package build

import "github.com/geo-gaussian/harry/internal/jail"

const (
	buildBootstrapEnvironment = "ASSUME_ALWAYS_YES"
	buildBootstrapDefault     = "yes"
)

// BuildBootstrapContext is the transient environment decision for one RUN
// step. It records the image environment and runtime copy, whether the
// build-jail default was applied, the explicit override source and step
// outcome. It is never serialized into image metadata, history, cache, state
// or logs.
type BuildBootstrapContext struct {
	ImageEnv       map[string]string
	RuntimeEnv     map[string]string
	DefaultApplied bool
	OverrideSource string
	StepOutcome    string
}

func newBuildBootstrapContext(config jail.ImageConfig) BuildBootstrapContext {
	imageEnv := config.Clone().Env
	runtimeEnv := make(map[string]string, len(imageEnv)+1)
	for key, value := range imageEnv {
		runtimeEnv[key] = value
	}
	bootstrap := BuildBootstrapContext{
		ImageEnv: imageEnv, RuntimeEnv: runtimeEnv, OverrideSource: "default",
	}
	if _, explicit := runtimeEnv[buildBootstrapEnvironment]; explicit {
		bootstrap.OverrideSource = "image"
		return bootstrap
	}
	runtimeEnv[buildBootstrapEnvironment] = buildBootstrapDefault
	bootstrap.DefaultApplied = true
	return bootstrap
}

func (bootstrap *BuildBootstrapContext) finish(runErr error, exitCode int) {
	bootstrap.StepOutcome = "failure"
	if runErr == nil && exitCode == 0 {
		bootstrap.StepOutcome = "success"
	}
}
