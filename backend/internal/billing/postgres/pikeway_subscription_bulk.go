package postgres

import (
	"context"
	"encoding/json"
	"fmt"

	dbent "github.com/TokenFlux/TokenRouter/ent"
	"github.com/TokenFlux/TokenRouter/internal/billing"
	"github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
)

// pikeway_subscription_bulk.go stores each result with its grant transaction.
// Savepoint rollback separates a failed item from its durable failure receipt.

func (m *SubscriptionMutations) PikewayBulkItem(ctx context.Context, operationID, payload string, id int64, mutate func(context.Context) error) (billing.PikewaySubscriptionActionItem, bool, error) {
	item := billing.PikewaySubscriptionActionItem{SubscriptionID: id}
	if m.client == nil || m.bound != nil || dbent.TxFromContext(ctx) != nil {
		return item, false, fmt.Errorf("bulk item requires an independently owned transaction")
	}
	tx, err := m.client.Tx(ctx)
	if err != nil {
		return item, false, err
	}
	defer func() { _ = tx.Rollback() }()
	txCtx := dbent.NewTxContext(ctx, tx)
	client := tx.Client()
	_, err = client.ExecContext(txCtx, `INSERT INTO pikeway_subscription_commands(operation_id,payload) VALUES ($1,$2::jsonb) ON CONFLICT DO NOTHING`, operationID, payload)
	if err != nil {
		return item, false, err
	}
	// The command row serializes a batch's competing retries and binds all IDs,
	// including those not yet attempted when the initial connection was lost.
	rows, err := client.QueryContext(txCtx, `SELECT payload=$2::jsonb FROM pikeway_subscription_commands WHERE operation_id=$1 FOR UPDATE`, operationID, payload)
	if err != nil {
		return item, false, err
	}
	var matches bool
	if !rows.Next() {
		err = rows.Err()
		_ = rows.Close()
		if err == nil {
			err = fmt.Errorf("subscription command missing")
		}
		return item, false, err
	}
	err = rows.Scan(&matches)
	_ = rows.Close()
	if err != nil {
		return item, false, err
	}
	if !matches {
		return item, false, apperror.Conflict("IDEMPOTENCY_KEY_CONFLICT", "idempotency key already used with a different request")
	}
	rows, err = client.QueryContext(txCtx, `SELECT result FROM pikeway_subscription_command_items WHERE operation_id=$1 AND subscription_id=$2`, operationID, id)
	if err != nil {
		return item, false, err
	}
	var saved []byte
	if rows.Next() {
		err = rows.Scan(&saved)
		_ = rows.Close()
		if err != nil {
			return item, false, err
		}
		err = json.Unmarshal(saved, &item)
		return item, true, err
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return item, false, err
	}
	if _, err = client.ExecContext(txCtx, "SAVEPOINT pikeway_subscription_item"); err != nil {
		return item, false, err
	}
	mutationErr := mutate(txCtx)
	if mutationErr != nil {
		if _, err = client.ExecContext(txCtx, "ROLLBACK TO SAVEPOINT pikeway_subscription_item"); err != nil {
			return item, false, err
		}
		item.Reason = apperror.Reason(mutationErr)
		item.Error = apperror.Message(mutationErr)
	} else {
		item.Success = true
	}
	saved, err = json.Marshal(item)
	if err != nil {
		return item, false, err
	}
	if _, err = client.ExecContext(txCtx, `INSERT INTO pikeway_subscription_command_items(operation_id,subscription_id,result) VALUES ($1,$2,$3::jsonb)`, operationID, id, string(saved)); err != nil {
		return item, false, err
	}
	if err = tx.Commit(); err != nil {
		return item, false, err
	}
	return item, false, nil
}
