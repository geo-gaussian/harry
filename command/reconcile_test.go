package command

import (
	"errors"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/spf13/viper"
)

func TestReconcileFactoryBuildsAService(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	service, err := reconcileFactory()
	if err != nil || service == nil {
		t.Fatalf("reconcileFactory = %v, %v", service, err)
	}
}

func TestReconcileFactoryReportsConfigAndHelperErrors(t *testing.T) {
	resetLifecycleHelperSeams(t)
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set("zfs.enabled", "invalid")
	if _, err := reconcileFactory(); err == nil {
		t.Fatal("reconcileFactory accepted invalid configuration")
	}
	viper.Reset()
	boom := errors.New("boom")
	newHelperClient = func() (*helper.Client, error) { return nil, boom }
	if _, err := reconcileFactory(); !errors.Is(err, boom) {
		t.Fatalf("helper client error = %v", err)
	}
	newHelperClient = func() (*helper.Client, error) { return &helper.Client{}, nil }
	newLifecycleZFSClient = func(*helper.Client) (*helper.ClientZFS, error) { return nil, boom }
	if _, err := reconcileFactory(); !errors.Is(err, boom) {
		t.Fatalf("zfs client error = %v", err)
	}
}
