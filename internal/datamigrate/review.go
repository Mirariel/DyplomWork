package datamigrate

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/jmoiron/sqlx"
)

// ReviewSummary — стан _migration_manual_review по source_table.
type ReviewSummary struct {
	SourceTable string `db:"source_table"`
	Total       int    `db:"total"`
	Resolved    int    `db:"resolved"`
	Pending     int    `db:"pending"`
}

// Review повертає підсумок ручного розбору.
func Review(db *sqlx.DB) ([]ReviewSummary, error) {
	out := make([]ReviewSummary, 0)
	err := db.Select(&out, `
		SELECT source_table,
		       COUNT(*)                                      AS total,
		       SUM(resolved_at IS NOT NULL)                  AS resolved,
		       SUM(resolved_at IS NULL)                      AS pending
		FROM _migration_manual_review
		GROUP BY source_table ORDER BY source_table`)
	return out, err
}

// PrintReview виводить підсумок ручного розбору.
func PrintReview(w io.Writer, rows []ReviewSummary) {
	fmt.Fprintf(w, "%-22s %8s %8s %8s\n", "_migration_manual_review", "total", "resolved", "pending")
	fmt.Fprintln(w, strings.Repeat("-", 50))
	total := 0
	for _, r := range rows {
		fmt.Fprintf(w, "%-22s %8d %8d %8d\n", r.SourceTable, r.Total, r.Resolved, r.Pending)
		total += r.Pending
	}
	fmt.Fprintf(w, "pending total: %d\n", total)
}

// targetTables — таблиці, в які ApplyResolved може писати credential_id.
var targetTables = map[string]bool{
	"balances": true, "trades": true, "positions": true,
	"orders": true, "smart_orders": true, "bots": true,
}

// ApplyResolved переносить рішення людини (resolved_credential_id) у цільові
// таблиці. Перевіряє, що обраний ключ належить тому ж користувачу і біржі.
// Повертає кількість застосованих рішень.
func ApplyResolved(db *sqlx.DB) (int, error) {
	type row struct {
		ID          int64  `db:"id"`
		TargetTable string `db:"target_table"`
		TargetID    *int64 `db:"target_id"`
		UserID      int64  `db:"user_id"`
		Exchange    string `db:"exchange"`
		Candidates  string `db:"candidate_credential_ids"`
		Resolved    int64  `db:"resolved_credential_id"`
	}
	tx, err := db.Beginx()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck

	var rows []row
	if err := tx.Select(&rows, `
		SELECT id, target_table, target_id, user_id, exchange, candidate_credential_ids, resolved_credential_id
		FROM _migration_manual_review
		WHERE resolved_credential_id IS NOT NULL AND resolved_at IS NULL
		ORDER BY id`); err != nil {
		return 0, err
	}
	applied := 0
	for _, r := range rows {
		if !targetTables[r.TargetTable] || r.TargetID == nil {
			return applied, fmt.Errorf("review id=%d: target %q/%v cannot be applied automatically", r.ID, r.TargetTable, r.TargetID)
		}
		var owner struct {
			UserID   int64  `db:"user_id"`
			Exchange string `db:"exchange"`
		}
		if err := tx.Get(&owner, `SELECT user_id, exchange FROM api_credentials WHERE id = ?`, r.Resolved); err != nil {
			return applied, fmt.Errorf("review id=%d: credential %d: %w", r.ID, r.Resolved, err)
		}
		if owner.UserID != r.UserID || (r.Exchange != "" && !strings.EqualFold(owner.Exchange, r.Exchange)) {
			return applied, fmt.Errorf("review id=%d: credential %d belongs to user %d/%s, expected %d/%s",
				r.ID, r.Resolved, owner.UserID, owner.Exchange, r.UserID, r.Exchange)
		}
		if r.Candidates != "" && !containsID(r.Candidates, r.Resolved) {
			return applied, fmt.Errorf("review id=%d: credential %d is not among candidates [%s]", r.ID, r.Resolved, r.Candidates)
		}
		if _, err := tx.Exec(`UPDATE `+r.TargetTable+` SET credential_id = ? WHERE id = ? AND credential_id IS NULL`,
			r.Resolved, *r.TargetID); err != nil {
			return applied, fmt.Errorf("review id=%d: update %s: %w", r.ID, r.TargetTable, err)
		}
		if _, err := tx.Exec(`UPDATE _migration_manual_review SET resolved_at = NOW() WHERE id = ?`, r.ID); err != nil {
			return applied, err
		}
		applied++
	}
	return applied, tx.Commit()
}

func containsID(list string, id int64) bool {
	for _, p := range strings.Split(list, ",") {
		if v, err := strconv.ParseInt(strings.TrimSpace(p), 10, 64); err == nil && v == id {
			return true
		}
	}
	return false
}
