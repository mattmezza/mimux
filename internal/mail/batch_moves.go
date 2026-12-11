// SPDX-License-Identifier: AGPL-3.0-only
package mail

import (
	"context"
	"errors"
	"fmt"

	"github.com/mattmezza/mimux/internal/store"
)

// MovePendingBatch keeps one move in the account queue at a time. Each call
// gets a fresh deadline and opens, searches, and other work can run between
// moves. The accepted batch outlives the caller's original wait budget.
func (m *Manager) MovePendingBatch(ctx context.Context, account string, moves []store.MessageMove) error {
	batchCtx := context.WithoutCancel(ctx)
	var firstErr error
	failures := 0
	for i, move := range moves {
		moveCtx, cancel := context.WithTimeout(batchCtx, submitTimeout)
		err := m.MovePending(moveCtx, move)
		cancel()
		if err == nil {
			continue
		}
		if firstErr == nil {
			firstErr = err
		}
		failures++
		if errors.Is(err, ErrBusy) {
			// A stalled account shouldn't hold the remaining optimistic moves
			// through a full queue timeout for every message.
			for _, remaining := range moves[i+1:] {
				m.finishPendingMove(remaining, err)
			}
			failures += len(moves) - i - 1
			m.changed(&store.Message{Account: account})
			break
		}
	}
	if firstErr != nil {
		return fmt.Errorf("couldn't finish moving %d of %d messages in %s: %w", failures, len(moves), account, firstErr)
	}
	return nil
}
