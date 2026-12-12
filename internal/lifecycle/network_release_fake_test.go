package lifecycle

import (
	"context"

	"github.com/geo-gaussian/harry-potter/internal/jail"
)

type fakeNetworkRelease struct {
	err     error
	calls   int
	targets []jail.Jail
}

func (f *fakeNetworkRelease) Release(_ context.Context, target jail.Jail) error {
	f.calls++
	f.targets = append(f.targets, target)
	return f.err
}
