package autoswitch

import (
	"context"
	"fmt"
	"time"

	"github.com/pratikbhadane24/multiclaude/internal/paths"
	"github.com/pratikbhadane24/multiclaude/internal/registry"
	"github.com/pratikbhadane24/multiclaude/internal/status"
)

// PickCached chooses the account to continue on from the usage cache only (no
// request, no keychain), by the rule every switch uses (status.PickSwitch):
// best Score first, without the accounts in h and those limited or logged out.
func PickCached(p paths.Paths, h status.Holds, now time.Time) (status.SwitchChoice, error) {
	accts, err := registry.Load(p)
	if err != nil {
		return status.SwitchChoice{}, fmt.Errorf("read accounts: %w", err)
	}
	cache, err := status.ReadCache(p)
	if err != nil {
		cache = status.Cache{} // missing or unreadable: every account is unknown
	}
	return h.Pick(accts, cache, now), nil
}

// ConfirmWith returns a Deps.Confirm that checks the choice with c.
func ConfirmWith(c status.Confirmer) func(context.Context, status.Holds) (status.SwitchChoice, error) {
	return func(ctx context.Context, h status.Holds) (status.SwitchChoice, error) {
		accts, err := registry.Load(c.Paths)
		if err != nil {
			return status.SwitchChoice{}, fmt.Errorf("read accounts: %w", err)
		}
		return c.Pick(ctx, accts, h), nil
	}
}
