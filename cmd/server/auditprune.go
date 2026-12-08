package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/virtuos/keyosk/internal/database"
	"github.com/virtuos/keyosk/internal/metrics"
)

// pruneAuditLog deletes the audit events older than the retention, which
// carry the addresses of who made a change and whose key or profile it was.
// A retention of zero keeps every event (#189).
func pruneAuditLog(ctx context.Context, store *database.Store, retentionDays int, now time.Time) {
	if retentionDays == 0 {
		return
	}
	n, err := store.DeleteAuditEventsBefore(ctx, now.AddDate(0, 0, -retentionDays))
	if err != nil {
		slog.Error("prune the audit log", "err", err)
		return
	}
	if n > 0 {
		slog.Info("pruned the audit log", "deleted", n, "retention_days", retentionDays)
	}
	metrics.JobSucceeded(metrics.JobAuditPrune)
}
