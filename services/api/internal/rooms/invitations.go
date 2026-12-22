package rooms

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"vyracom/services/api/internal/auth"
)

type Invitation struct {
	Token         string    `json:"token"`
	Code          string    `json:"code"`
	ExpiresAt     time.Time `json:"expiresAt"`
	CodeExpiresAt time.Time `json:"codeExpiresAt"`
}

// Joined is what a device receives when it creates or joins a room.
type Joined struct {
	RoomID     string      `json:"roomId"`
	MemberID   string      `json:"memberId"`
	Invitation *Invitation `json:"invitation,omitempty"`
	Session    string      `json:"-"`
}

// CreateRoom opens a room. Repeating it with the same key returns the same room and owner.
func (s *Service) CreateRoom(ctx context.Context, title, name, mode, key string) (j Joined, err error) {
	digest := s.idempotencyDigest("create", key)
	err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		found, err := s.resume(ctx, tx, digest, &j)
		if err != nil {
			return err
		}
		if !found {
			j.RoomID, j.MemberID = uuid.NewString(), uuid.NewString()
			if _, err := tx.Exec(ctx, `
				insert into rooms (id, media_name, owner_member_id, title, mode, max_participants, expires_at)
				values ($1, $2, $3, $4, $5, $6, $7)`,
				j.RoomID, auth.NewToken(), j.MemberID, title, mode, modeCap(mode), time.Now().Add(roomTTL)); err != nil {
				return err
			}
			if err := s.addMember(ctx, tx, &j, name, "owner", digest); err != nil {
				return err
			}
			if err := audit(ctx, tx, j.RoomID, &j.MemberID, "room_created", nil); err != nil {
				return err
			}
		}
		inv, err := s.rotateInvitation(ctx, tx, j.RoomID)
		j.Invitation = &inv
		return err
	})
	return j, err
}

// Redeem exchanges an invitation link token or short code for a membership.
func (s *Service) Redeem(ctx context.Context, secret, name, key string) (j Joined, err error) {
	digest := s.idempotencyDigest("redeem:"+secret, key)
	var found bool
	err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) (err error) {
		found, err = s.resume(ctx, tx, digest, &j)
		return err
	})
	if err != nil || found {
		return j, err
	}
	// The matching invitation must still be live once the room lock is held.
	const live = `select room_id from invitations where revoked_at is null and
		((token_digest = $1 and expires_at > now()) or (code_digest = $2 and code_expires_at > now()))`
	args := []any{s.Digest.Digest("invite", secret), s.Digest.Digest("code", auth.NormalizeCode(secret))}
	if err := s.DB.QueryRow(ctx, live, args...).Scan(&j.RoomID); errors.Is(err, pgx.ErrNoRows) {
		return j, errInvitation
	} else if err != nil {
		return j, err
	}
	j.MemberID = uuid.NewString()
	err = s.mutate(ctx, j.RoomID, false, func(tx pgx.Tx, room Room) error {
		var id string
		if err := tx.QueryRow(ctx, live, args...).Scan(&id); errors.Is(err, pgx.ErrNoRows) {
			return errInvitation
		} else if err != nil {
			return err
		}
		if room.Locked {
			return errLocked
		}
		n, err := countMembers(ctx, tx, room.ID)
		if err != nil {
			return err
		}
		if n >= room.MaxParticipants {
			return errFull
		}
		if err := s.addMember(ctx, tx, &j, name, "rider", digest); err != nil {
			return err
		}
		return audit(ctx, tx, room.ID, &j.MemberID, "member_joined", nil)
	})
	return j, err
}

// RotateInvitation replaces the room's invitation, so older links and codes stop working.
func (s *Service) RotateInvitation(ctx context.Context, a Actor) (inv Invitation, err error) {
	if !a.isHost() {
		return inv, errForbidden
	}
	err = s.mutate(ctx, a.Room.ID, false, func(tx pgx.Tx, _ Room) (err error) {
		if inv, err = s.rotateInvitation(ctx, tx, a.Room.ID); err != nil {
			return err
		}
		return audit(ctx, tx, a.Room.ID, &a.ID, "invitation_rotated", nil)
	})
	return inv, err
}

func (s *Service) rotateInvitation(ctx context.Context, tx pgx.Tx, roomID string) (Invitation, error) {
	inv := Invitation{Token: auth.NewToken(), Code: auth.NewCode(), CodeExpiresAt: time.Now().Add(codeTTL)}
	if _, err := tx.Exec(ctx, `update invitations set revoked_at = now() where room_id = $1 and revoked_at is null`, roomID); err != nil {
		return inv, err
	}
	err := tx.QueryRow(ctx, `
		insert into invitations (room_id, token_digest, code_digest, expires_at, code_expires_at)
		select id, $2, $3, expires_at, least($4, expires_at) from rooms where id = $1
		returning expires_at, code_expires_at`,
		roomID, s.Digest.Digest("invite", inv.Token), s.Digest.Digest("code", inv.Code), inv.CodeExpiresAt).
		Scan(&inv.ExpiresAt, &inv.CodeExpiresAt)
	return inv, err
}

func (s *Service) idempotencyDigest(scope, key string) []byte {
	if key == "" {
		return nil
	}
	return s.Digest.Digest("idempotency:"+scope, key)
}

// resume finds the membership a repeated request already created and gives it a fresh session.
func (s *Service) resume(ctx context.Context, tx pgx.Tx, digest []byte, j *Joined) (bool, error) {
	if digest == nil {
		return false, nil
	}
	err := tx.QueryRow(ctx, `
		select m.room_id, m.id from members m join rooms r on r.id = m.room_id
		where m.idempotency_digest = $1 and m.joined_at > $2 and m.status = 'active' and r.status = 'active'`,
		digest, time.Now().Add(-idempotentFor)).Scan(&j.RoomID, &j.MemberID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, s.addSession(ctx, tx, j)
}

func (s *Service) addMember(ctx context.Context, tx pgx.Tx, j *Joined, name, role string, digest []byte) error {
	_, err := tx.Exec(ctx, `insert into members (id, room_id, display_name, role, idempotency_digest) values ($1, $2, $3, $4, $5)`,
		j.MemberID, j.RoomID, name, role, digest)
	if isUniqueViolation(err) {
		return errIdempotentDup
	}
	if err != nil {
		return err
	}
	return s.addSession(ctx, tx, j)
}

func (s *Service) addSession(ctx context.Context, tx pgx.Tx, j *Joined) error {
	j.Session = auth.NewToken()
	_, err := tx.Exec(ctx, `insert into guest_sessions (member_id, digest, expires_at) values ($1, $2, $3)`,
		j.MemberID, s.Digest.Digest("session", j.Session), time.Now().Add(roomTTL))
	return err
}

func countMembers(ctx context.Context, tx pgx.Tx, roomID string) (n int, err error) {
	err = tx.QueryRow(ctx, `select count(*) from members where room_id = $1 and status = 'active'`, roomID).Scan(&n)
	return
}
