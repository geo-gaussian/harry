package network

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/runner"
)

func TestPFAdapterValidateConfig(t *testing.T) {
	ctx := context.Background()

	fake := runner.NewFake(runner.Response{})
	adapter := NewPF(fake)
	if err := adapter.ValidateConfig(ctx, "/etc/pf.conf"); err != nil {
		t.Fatalf("ValidateConfig error: %v", err)
	}
	calls := fake.Calls()
	if len(calls) != 1 || calls[0].Name != DefaultPFCTLBinary ||
		strings.Join(calls[0].Args, " ") != "-nf /etc/pf.conf" {
		t.Fatalf("calls = %+v, want pfctl -nf /etc/pf.conf", calls)
	}

	fake = runner.NewFake(runner.Response{ExitCode: 1, Stderr: []byte("pfctl: Syntax error in config file\n")})
	if err := NewPF(fake).ValidateConfig(ctx, "/tmp/candidate"); !errors.Is(err, ErrPFSyntax) {
		t.Fatalf("ValidateConfig error = %v, want ErrPFSyntax", err)
	}

	boom := errors.New("boom")
	fake = runner.NewFake(runner.Response{Err: boom})
	if err := NewPF(fake).ValidateConfig(ctx, "/tmp/candidate"); !errors.Is(err, boom) {
		t.Fatalf("ValidateConfig error = %v, want %v", err, boom)
	}
}

func TestPFAdapterReloadConfig(t *testing.T) {
	ctx := context.Background()

	fake := runner.NewFake(runner.Response{})
	adapter := NewPF(fake)
	if err := adapter.ReloadConfig(ctx, "/etc/pf.conf"); err != nil {
		t.Fatalf("ReloadConfig error: %v", err)
	}
	calls := fake.Calls()
	if len(calls) != 1 || calls[0].Name != DefaultPFCTLBinary ||
		strings.Join(calls[0].Args, " ") != "-f /etc/pf.conf" {
		t.Fatalf("calls = %+v, want pfctl -f /etc/pf.conf", calls)
	}

	fake = runner.NewFake(runner.Response{ExitCode: 1, Stderr: []byte("pfctl: pf not enabled\n")})
	if err := NewPF(fake).ReloadConfig(ctx, "/etc/pf.conf"); !errors.Is(err, ErrPFDisabled) {
		t.Fatalf("ReloadConfig error = %v, want ErrPFDisabled", err)
	}

	fake = runner.NewFake(runner.Response{ExitCode: 1, Stderr: []byte("pfctl: permission denied\n")})
	if err := NewPF(fake).ReloadConfig(ctx, "/etc/pf.conf"); err == nil ||
		!strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("ReloadConfig error = %v, want the pfctl failure", err)
	}

	boom := errors.New("boom")
	fake = runner.NewFake(runner.Response{Err: boom})
	if err := NewPF(fake).ReloadConfig(ctx, "/etc/pf.conf"); !errors.Is(err, boom) {
		t.Fatalf("ReloadConfig error = %v, want %v", err, boom)
	}
}
