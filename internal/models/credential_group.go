package models

import (
	"database/sql"
	"errors"
	"time"

	"github.com/jmoiron/sqlx"
)

// CredentialGroup — іменована група API ключів користувача.
type CredentialGroup struct {
	ID        int64     `db:"id"         json:"id"`
	UserID    int64     `db:"user_id"    json:"user_id"`
	Name      string    `db:"name"       json:"name"`
	CreatedAt time.Time `db:"created_at" json:"created_at"`
}

// CredentialGroupWithMembers — група з переліком credential_id.
type CredentialGroupWithMembers struct {
	CredentialGroup
	MemberIDs []int64 `json:"member_ids"`
}

var (
	// ErrGroupNotFound — групи немає або вона належить іншому користувачу.
	ErrGroupNotFound = errors.New("group not found")
	// ErrGroupMemberNotFound — серед учасників є чужий або неіснуючий акаунт.
	ErrGroupMemberNotFound = errors.New("credential not found")
)

// CredentialGroupRepository — DB-операції для груп API ключів.
type CredentialGroupRepository struct {
	db *sqlx.DB
}

func NewCredentialGroupRepository(db *sqlx.DB) *CredentialGroupRepository {
	return &CredentialGroupRepository{db: db}
}

// Create створює групу разом з учасниками в одній транзакції.
func (r *CredentialGroupRepository) Create(g *CredentialGroup, credentialIDs []int64) error {
	tx, err := r.db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	res, err := tx.Exec(
		`INSERT INTO credential_groups (user_id, name) VALUES (?, ?)`,
		g.UserID, g.Name,
	)
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	if err := insertMembers(tx, id, g.UserID, credentialIDs); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	g.ID = id
	return nil
}

// ListByUser повертає всі групи користувача з member_ids.
func (r *CredentialGroupRepository) ListByUser(userID int64) ([]CredentialGroupWithMembers, error) {
	groups := make([]CredentialGroup, 0)
	if err := r.db.Select(&groups,
		`SELECT id, user_id, name, created_at FROM credential_groups WHERE user_id = ? ORDER BY name`, userID); err != nil {
		return nil, err
	}

	result := make([]CredentialGroupWithMembers, len(groups))
	for i, g := range groups {
		result[i].CredentialGroup = g

		var memberIDs []int64
		if err := r.db.Select(&memberIDs,
			`SELECT credential_id FROM credential_group_members WHERE group_id = ?`, g.ID); err != nil {
			return nil, err
		}
		if memberIDs == nil {
			memberIDs = []int64{}
		}
		result[i].MemberIDs = memberIDs
	}
	return result, nil
}

// Delete видаляє групу (каскадно видаляє members).
func (r *CredentialGroupRepository) Delete(id, userID int64) error {
	_, err := r.db.Exec(
		`DELETE FROM credential_groups WHERE id = ? AND user_id = ?`, id, userID)
	return err
}

// SetMembers замінює всіх учасників групи користувача userID на новий перелік.
// Чужа група — ErrGroupNotFound, чужий акаунт у переліку — ErrGroupMemberNotFound.
func (r *CredentialGroupRepository) SetMembers(groupID, userID int64, credentialIDs []int64) error {
	tx, err := r.db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	var owned int64
	err = tx.Get(&owned, `SELECT id FROM credential_groups WHERE id = ? AND user_id = ? FOR UPDATE`, groupID, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrGroupNotFound
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM credential_group_members WHERE group_id = ?`, groupID); err != nil {
		return err
	}
	if err := insertMembers(tx, groupID, userID, credentialIDs); err != nil {
		return err
	}
	return tx.Commit()
}

// insertMembers додає до групи лише акаунти самого користувача.
func insertMembers(tx *sqlx.Tx, groupID, userID int64, credentialIDs []int64) error {
	seen := make(map[int64]bool, len(credentialIDs))
	for _, cid := range credentialIDs {
		if seen[cid] {
			continue
		}
		seen[cid] = true
		res, err := tx.Exec(`
			INSERT INTO credential_group_members (group_id, credential_id)
			SELECT ?, id FROM api_credentials WHERE id = ? AND user_id = ?`, groupID, cid, userID)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return ErrGroupMemberNotFound
		}
	}
	return nil
}
