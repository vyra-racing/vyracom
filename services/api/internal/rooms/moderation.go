package rooms

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

type Lease struct {
	ID        string    `json:"id"`
	MemberID  string    `json:"memberId"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type PolicyChange struct {
	Mode            *string `json:"mode"`
	MaxParticipants *int    `json:"maxParticipants"`
	Locked          *bool   `json:"locked"`
}

func (s *Service) UpdatePolicy(ctx context.Context, a Actor, c PolicyChange) error {
	if !a.isHost() {
		return errForbidden
	}
	return s.mutate(ctx, a.Room.ID, false, func(tx pgx.Tx, room Room) error {
		changed := map[string]any{}
		if c.Mode != nil && *c.Mode != room.Mode {
			room.Mode, room.MaxParticipants = *c.Mode, modeCap(*c.Mode)
			changed["mode"] = room.Mode
			if _, err := tx.Exec(ctx, `delete from speaker_leases where room_id = $1`, room.ID); err != nil {
				return err
			}
		}
		if c.MaxParticipants != nil {
			if *c.MaxParticipants < 2 || *c.MaxParticipants > modeCap(room.Mode) {
				return invalid("maxParticipants is out of range for this mode")
			}
			room.MaxParticipants = *c.MaxParticipants
			changed["maxParticipants"] = room.MaxParticipants
		}
		if c.Locked != nil {
			room.Locked = *c.Locked
			changed["locked"] = room.Locked
		}
		n, err := countMembers(ctx, tx, room.ID)
		if err != nil {
			return err
		}
		if n > room.MaxParticipants {
			return errTooMany
		}
		if _, err := tx.Exec(ctx, `update rooms set mode = $2, max_participants = $3, locked = $4 where id = $1`,
			room.ID, room.Mode, room.MaxParticipants, room.Locked); err != nil {
			return err
		}
		return audit(ctx, tx, room.ID, &a.ID, "policy_updated", changed)
	})
}

type MemberChange struct {
	Role     *string `json:"role"`
	CanSpeak *bool   `json:"canSpeak"`
}

// target loads a member the actor is allowed to moderate.
func target(ctx context.Context, tx pgx.Tx, a Actor, memberID string) (Member, error) {
	rows, _ := tx.Query(ctx, `select `+memberColumns+` from members m where m.room_id = $1 and m.id = $2 and m.status = 'active'`, a.Room.ID, memberID)
	m, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Member])
	if errors.Is(err, pgx.ErrNoRows) {
		return m, errNoMember
	}
	if err == nil && (m.Role == "owner" || (m.Role == "moderator" && a.Role != "owner")) {
		return m, errForbidden
	}
	return m, err
}

func (s *Service) UpdateMember(ctx context.Context, a Actor, memberID string, c MemberChange) error {
	if !a.isHost() || (c.Role != nil && a.Role != "owner") {
		return errForbidden
	}
	return s.mutate(ctx, a.Room.ID, false, func(tx pgx.Tx, _ Room) error {
		m, err := target(ctx, tx, a, memberID)
		if err != nil {
			return err
		}
		if c.Role != nil {
			m.Role = *c.Role
		}
		if c.CanSpeak != nil {
			m.CanSpeak = *c.CanSpeak
		}
		if _, err := tx.Exec(ctx, `update members set role = $2, can_speak = $3 where id = $1`, m.ID, m.Role, m.CanSpeak); err != nil {
			return err
		}
		if !m.CanSpeak {
			if _, err := tx.Exec(ctx, `delete from speaker_leases where member_id = $1`, m.ID); err != nil {
				return err
			}
		}
		return audit(ctx, tx, a.Room.ID, &a.ID, "member_updated", map[string]any{"member": m.ID, "role": m.Role, "canSpeak": m.CanSpeak})
	})
}

func (s *Service) RemoveMember(ctx context.Context, a Actor, memberID string) error {
	if !a.isHost() {
		return errForbidden
	}
	return s.mutate(ctx, a.Room.ID, false, func(tx pgx.Tx, _ Room) error {
		m, err := target(ctx, tx, a, memberID)
		if err != nil {
			return err
		}
		for _, sql := range []string{
			`update members set status = 'revoked', revoked_at = now() where id = $1`,
			`update guest_sessions set revoked_at = now() where member_id = $1 and revoked_at is null`,
			`delete from speaker_leases where member_id = $1`,
		} {
			if _, err := tx.Exec(ctx, sql, m.ID); err != nil {
				return err
			}
		}
		return audit(ctx, tx, a.Room.ID, &a.ID, "member_removed", map[string]any{"member": m.ID})
	})
}

// AcquireLease grants or renews a speaking slot. Owners and leaders may take the oldest rider's slot.
func (s *Service) AcquireLease(ctx context.Context, a Actor) (l Lease, err error) {
	l.MemberID, l.ExpiresAt = a.ID, time.Now().Add(leaseTTL)

	// Renewing changes nobody's permissions, so it needs no round trip to LiveKit.
	err = s.DB.QueryRow(ctx, `update speaker_leases set expires_at = $2 where member_id = $1 and expires_at > now() returning id`,
		a.ID, l.ExpiresAt).Scan(&l.ID)
	if !errors.Is(err, pgx.ErrNoRows) {
		return l, err
	}

	err = s.mutate(ctx, a.Room.ID, true, func(tx pgx.Tx, room Room) error {
		if room.Mode != "moderated" {
			return errNotModerated
		}
		// The role or block may have changed since the request was authenticated.
		var role string
		var canSpeak bool
		err := tx.QueryRow(ctx, `select role, can_speak from members where id = $1 and status = 'active'`, a.ID).Scan(&role, &canSpeak)
		if errors.Is(err, pgx.ErrNoRows) {
			return errUnauthorized
		}
		if err != nil {
			return err
		}
		if !canSpeak {
			return errBlocked
		}
		if err := dropExpiredLeases(ctx, tx, room.ID); err != nil {
			return err
		}
		var used int
		if err := tx.QueryRow(ctx, `select count(*) from speaker_leases where room_id = $1 and member_id <> $2`, room.ID, a.ID).Scan(&used); err != nil {
			return err
		}
		if used >= speakerSlots {
			if !hasPriority(role) {
				return errNoSlot
			}
			tag, err := tx.Exec(ctx, `
				delete from speaker_leases where id = (
					select l.id from speaker_leases l join members m on m.id = l.member_id
					where l.room_id = $1 and m.role not in ('owner', 'leader') order by l.granted_at limit 1)`, room.ID)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return errNoSlot
			}
		}
		return tx.QueryRow(ctx, `
			insert into speaker_leases (room_id, member_id, expires_at) values ($1, $2, $3)
			on conflict (member_id) do update set expires_at = excluded.expires_at returning id`,
			room.ID, a.ID, l.ExpiresAt).Scan(&l.ID)
	})
	return l, err
}

// ReleaseLease ends a speaking slot. Hosts may end anyone's, except that only the owner may end a moderator's.
func (s *Service) ReleaseLease(ctx context.Context, a Actor, leaseID string) error {
	return s.mutate(ctx, a.Room.ID, false, func(tx pgx.Tx, _ Room) error {
		var holder string
		err := tx.QueryRow(ctx, `select member_id from speaker_leases where id = $1 and room_id = $2`, leaseID, a.Room.ID).Scan(&holder)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // already released
		}
		if err != nil {
			return err
		}
		if holder != a.ID {
			if !a.isHost() {
				return errForbidden
			}
			if _, err := target(ctx, tx, a, holder); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `delete from speaker_leases where id = $1`, leaseID)
		return err
	})
}

func dropExpiredLeases(ctx context.Context, tx pgx.Tx, roomID string) error {
	_, err := tx.Exec(ctx, `delete from speaker_leases where room_id = $1 and expires_at <= now()`, roomID)
	return err
}

func listLeases(ctx context.Context, q queryer, roomID string) ([]Lease, error) {
	rows, _ := q.Query(ctx, `select id, member_id, expires_at from speaker_leases where room_id = $1 and expires_at > now() order by granted_at`, roomID)
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Lease])
}
