package store

import (
	"context"
)

// Invitation JSON matches `invitations` change-log rows.
type Invitation struct {
	ID        string `json:"id"`
	OrgID     string `json:"orgId"`
	Email     string `json:"email"`
	Role      string `json:"role"`
	Status    string `json:"status"`
	InviterID string `json:"inviterId"`
	CreatedAt int64  `json:"createdAt"`
	ExpiresAt int64  `json:"expiresAt"`
}

const invCols = `id, org_id, email, role, status, inviter_id, created_at, expires_at`

func scanInv(row interface{ Scan(...any) error }) (*Invitation, error) {
	var i Invitation
	if err := row.Scan(&i.ID, &i.OrgID, &i.Email, &i.Role, &i.Status, &i.InviterID, &i.CreatedAt, &i.ExpiresAt); err != nil {
		return nil, mapErr(err)
	}
	return &i, nil
}

func CreateInvitation(ctx context.Context, q Q, i *Invitation) error {
	i.Status = "pending"
	return exec(ctx, q, `INSERT INTO invitations (`+invCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		i.ID, i.OrgID, i.Email, i.Role, i.Status, i.InviterID, i.CreatedAt, i.ExpiresAt)
}

func InvitationByID(ctx context.Context, q Q, id string) (*Invitation, error) {
	return scanInv(q.QueryRowContext(ctx, `SELECT `+invCols+` FROM invitations WHERE id = ?`, id))
}

// ListPendingInvitations returns unexpired pending invitations of an org.
func ListPendingInvitations(ctx context.Context, q Q, orgID string, now int64) ([]Invitation, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+invCols+` FROM invitations
		WHERE org_id = ? AND status = 'pending' AND expires_at > ? ORDER BY created_at DESC`, orgID, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Invitation{}
	for rows.Next() {
		i, err := scanInv(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *i)
	}
	return out, rows.Err()
}

func RevokeInvitation(ctx context.Context, q Q, orgID, id string) error {
	return execOne(ctx, q, `UPDATE invitations SET status = 'revoked' WHERE id = ? AND org_id = ? AND status = 'pending'`, id, orgID)
}

func MarkInvitationAccepted(ctx context.Context, q Q, id, userID string) error {
	return execOne(ctx, q, `UPDATE invitations SET status = 'accepted', accepted_by = ? WHERE id = ? AND status = 'pending'`, userID, id)
}
