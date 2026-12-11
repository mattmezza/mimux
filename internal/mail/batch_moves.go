// SPDX-License-Identifier: AGPL-3.0-only
package mail

import (
	"context"
	"fmt"
	"sync/atomic"

	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/mattmezza/mimux/internal/store"
)

// MovePendingBatch lets one account worker claim a batch. The queue deadline
// bounds the wait to start, and each move gets its own execution budget.
func (m *Manager) MovePendingBatch(ctx context.Context, account string, moves []store.MessageMove) error {
	accountMessage := store.Message{Account: account}
	cancelBatch := func(reason error) error {
		for _, move := range moves {
			m.finishPendingMove(move, reason)
		}
		m.changed(&accountMessage)
		return fmt.Errorf("couldn't move %d messages in %s: %w", len(moves), account, reason)
	}
	worker := m.account(account)
	if worker == nil {
		return cancelBatch(fmt.Errorf("account is unavailable"))
	}
	var claimed atomic.Bool
	err := worker.submit(ctx, func(c *imapclient.Client) error {
		if !claimed.CompareAndSwap(false, true) {
			return nil
		}
		defer m.changed(&accountMessage)
		var firstErr error
		failures := 0
		for _, move := range moves {
			moveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), submitTimeout)
			moveErr := m.movePending(moveCtx, c, move)
			cancel()
			if moveErr != nil {
				failures++
				if firstErr == nil {
					firstErr = moveErr
				}
			}
		}
		if firstErr != nil {
			m.Toast(fmt.Sprintf("Couldn't move %d of %d messages in %s: %v", failures, len(moves), account, firstErr))
		}
		return nil
	})
	// Once the worker has claimed the batch, it owns reporting and cleanup,
	// even if submit stops waiting while the account is still moving mail.
	if claimed.CompareAndSwap(false, true) {
		return cancelBatch(err)
	}
	return nil
}
