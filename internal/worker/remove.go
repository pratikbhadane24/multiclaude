package worker

import (
	"context"
	"fmt"
	"slices"

	"github.com/pratikbhadane24/multiclaude/internal/consts"
)

// RemoveAccount removes the named account from the worker with its own
// `ccm remove`, answering its confirmation, and with --purge when purge is
// set. removed is false when the worker does not have the account.
// Piping "y" (not a --yes flag) keeps this working with older worker ccm.
func (s *Setup) RemoveAccount(ctx context.Context, name string, purge bool) (removed bool, err error) {
	if name == consts.MainName || !consts.AccountNameRE.MatchString(name) {
		return false, fmt.Errorf("refusing to remove %q on the worker", name)
	}
	have, err := s.RemoteAccounts(ctx)
	if err != nil {
		return false, err
	}
	if !slices.ContainsFunc(have, func(e ListEntry) bool { return e.Name == name }) {
		return false, nil
	}
	cmd := fmt.Sprintf("printf 'y\\n' | %s remove %s", remoteCCM, shQuote(name))
	if purge {
		cmd += " --purge"
	}
	if err := s.runOK(ctx, cmd); err != nil {
		return false, err
	}
	return true, nil
}

// WithoutAccount returns a copy of ws with name dropped from every
// worker's account list.
func WithoutAccount(ws []Worker, name string) []Worker {
	out := make([]Worker, 0, len(ws))
	for _, w := range ws {
		w.Accounts = slices.DeleteFunc(slices.Clone(w.Accounts), func(a string) bool { return a == name })
		out = append(out, w)
	}
	return out
}
