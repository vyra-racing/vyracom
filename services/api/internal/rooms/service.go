// Package rooms owns room policy, membership, invitations and speaking permissions.
package rooms

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"vyracom/services/api/internal/auth"
	"vyracom/services/api/internal/livekit"
)

const (
	roomTTL       = 24 * time.Hour
	codeTTL       = 2 * time.Hour
	leaseTTL      = 30 * time.Second
	idempotentFor = 10 * time.Minute
	retention     = 30 * 24 * time.Hour
	speakerSlots  = 4
	openCap       = 20
	largeCap      = 100
)

// Media is the part of LiveKit the control plane depends on.
type Media interface {
	EnsureRoom(ctx context.Context, room string) error
	DeleteRoom(ctx context.Context, room string) error
	SetRoomMetadata(ctx context.Context, room, metadata string) error
	Participants(ctx context.Context, room string) ([]livekit.Participant, error)
	SetCanPublish(ctx context.Context, room, identity string, allowed bool) error
	RemoveParticipant(ctx context.Context, room, identity string) error
	Token(room, identity, name string, canPublish bool) (string, error)
	WebhookRoom(r *http.Request) (string, error)
}

type Service struct {
	DB     *pgxpool.Pool
	Media  Media
	Digest auth.Digester
}

// Error is a failure the client can act on.
type Error struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Code }

var (
	errUnauthorized  = &Error{401, "unauthorized", "You are not a member of this ride."}
	errForbidden     = &Error{403, "forbidden", "Your role does not allow this."}
	errRoomClosed    = &Error{410, "room_closed", "This ride has ended."}
	errNoMember      = &Error{404, "member_not_found", "That rider is no longer in the ride."}
	errInvitation    = &Error{404, "invitation_invalid", "This invitation is not valid or has expired."}
	errLocked        = &Error{403, "room_locked", "The host has locked this ride."}
	errFull          = &Error{409, "room_full", "This ride is full."}
	errTooMany       = &Error{409, "too_many_members", "There are more riders than this setting allows."}
	errMediaDown     = &Error{503, "media_unavailable", "The voice server is not responding. Try again."}
	errNotModerated  = &Error{409, "not_moderated", "Speaking slots are only used in moderated mode."}
	errBlocked       = &Error{403, "blocked", "The host has set you to listen only."}
	errNoSlot        = &Error{409, "no_slot", "All speaking slots are in use."}
	errIdempotentDup = &Error{409, "request_in_progress", "The same request is already being processed."}
)

type Room struct {
	ID              string    `json:"id"`
	MediaName       string    `json:"-"`
	Title           string    `json:"title"`
	Mode            string    `json:"mode"`
	MaxParticipants int       `json:"maxParticipants"`
	Locked          bool      `json:"locked"`
	Status          string    `json:"-"`
	Revision        int64     `json:"revision"`
	ExpiresAt       time.Time `json:"expiresAt"`
}

const roomColumns = `r.id, r.media_name, r.title, r.mode, r.max_participants, r.locked, r.status, r.revision, r.expires_at`

type Member struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	Role        string `json:"role"`
	CanSpeak    bool   `json:"canSpeak"`
}

const memberColumns = `m.id, m.display_name, m.role, m.can_speak`

// Actor is the authenticated member making a request.
type Actor struct {
	Room Room
	Member
}

func (a Actor) isHost() bool { return a.Role == "owner" || a.Role == "moderator" }

func hasPriority(role string) bool { return role == "owner" || role == "leader" }

func canPublish(mode string, m Member, leased bool) bool {
	switch mode {
	case "open":
		return m.CanSpeak
	case "moderated":
		return m.CanSpeak && leased
	default: // announcement
		return m.CanSpeak && hasPriority(m.Role)
	}
}

func modeCap(mode string) int {
	if mode == "open" {
		return openCap
	}
	return largeCap
}

func (s *Service) authenticate(ctx context.Context, roomID, session string) (Actor, error) {
	rows, _ := s.DB.Query(ctx, `
		select `+roomColumns+`, `+memberColumns+`
		from guest_sessions g join members m on m.id = g.member_id join rooms r on r.id = m.room_id
		where g.digest = $1 and r.id = $2 and g.revoked_at is null and g.expires_at > now() and m.status = 'active'`,
		s.Digest.Digest("session", session), roomID)
	a, err := pgx.CollectExactlyOneRow(rows, func(row pgx.CollectableRow) (a Actor, err error) {
		r := &a.Room
		err = row.Scan(&r.ID, &r.MediaName, &r.Title, &r.Mode, &r.MaxParticipants, &r.Locked, &r.Status, &r.Revision, &r.ExpiresAt,
			&a.ID, &a.DisplayName, &a.Role, &a.CanSpeak)
		return
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return a, errUnauthorized
	}
	if err == nil && (a.Room.Status != "active" || time.Now().After(a.Room.ExpiresAt)) {
		return a, errRoomClosed
	}
	return a, err
}

func lockRoom(ctx context.Context, tx pgx.Tx, roomID string) (Room, error) {
	rows, _ := tx.Query(ctx, `select `+roomColumns+` from rooms r where r.id = $1 for update`, roomID)
	return pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Room])
}

// mutate changes an active room while holding its lock, then applies the result to LiveKit.
// With strict set, the change is committed only once LiveKit has confirmed it.
func (s *Service) mutate(ctx context.Context, roomID string, strict bool, fn func(pgx.Tx, Room) error) error {
	// A client that disconnects must not stop a change half way.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	var room Room
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) (err error) {
		if room, err = lockRoom(ctx, tx, roomID); err != nil {
			return err
		}
		if room.Status != "active" {
			return errRoomClosed
		}
		if err = fn(tx, room); err != nil {
			return err
		}
		if err = tx.QueryRow(ctx, `update rooms set revision = revision + 1 where id = $1 returning revision`, roomID).Scan(&room.Revision); err != nil {
			return err
		}
		if strict {
			if err := s.applyToMedia(ctx, tx, roomID); err != nil {
				slog.ErrorContext(ctx, "media rejected change", "room", roomID, "err", err)
				return errMediaDown
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !strict {
		// The database already denies access, and Run retries if LiveKit is unreachable now.
		if err := s.Reconcile(ctx, roomID); err != nil {
			slog.ErrorContext(ctx, "reconcile", "room", roomID, "err", err)
		}
	}
	// Clients refetch the room when its metadata changes.
	if err := s.Media.SetRoomMetadata(ctx, room.MediaName, strconv.FormatInt(room.Revision, 10)); err != nil {
		slog.ErrorContext(ctx, "notify clients", "room", roomID, "err", err)
	}
	return nil
}

// Reconcile makes LiveKit match PostgreSQL. It is idempotent, so any event may trigger it any number of times.
func (s *Service) Reconcile(ctx context.Context, roomID string) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error { return s.applyToMedia(ctx, tx, roomID) })
}

func (s *Service) applyToMedia(ctx context.Context, tx pgx.Tx, roomID string) error {
	// The lock keeps an older snapshot from overwriting a newer one.
	room, err := lockRoom(ctx, tx, roomID)
	if err != nil {
		return err
	}
	if room.Status != "active" {
		return s.Media.DeleteRoom(ctx, room.MediaName)
	}
	members, err := listMembers(ctx, tx, roomID)
	if err != nil {
		return err
	}
	leases, err := listLeases(ctx, tx, roomID)
	if err != nil {
		return err
	}
	leased := map[string]bool{}
	for _, l := range leases {
		leased[l.MemberID] = true
	}
	allowed := map[string]bool{}
	for _, m := range members {
		allowed[m.ID] = canPublish(room.Mode, m, leased[m.ID])
	}
	present, err := s.Media.Participants(ctx, room.MediaName)
	if err != nil {
		return err
	}
	var grant []string
	for _, p := range present {
		want, isMember := allowed[p.Identity]
		switch {
		case !isMember:
			err = s.Media.RemoveParticipant(ctx, room.MediaName, p.Identity)
		case p.CanPublish && !want:
			err = s.Media.SetCanPublish(ctx, room.MediaName, p.Identity, false)
		case !p.CanPublish && want:
			grant = append(grant, p.Identity)
		}
		if err != nil {
			return err
		}
	}
	// Every revocation is confirmed by now, so new speakers cannot exceed the slot limit.
	for _, id := range grant {
		if err := s.Media.SetCanPublish(ctx, room.MediaName, id, true); err != nil {
			return err
		}
	}
	return nil
}

// Run expires leases and rooms, repairs missed webhooks and deletes old rooms until ctx ends.
func (s *Service) Run(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for i := 0; ; i++ {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if err := s.sweep(ctx, i%12 == 0); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "sweep", "err", err)
			}
		}
	}
}

func (s *Service) sweep(ctx context.Context, full bool) error {
	if full {
		if _, err := s.DB.Exec(ctx, `delete from rooms where closed_at < $1`, time.Now().Add(-retention)); err != nil {
			return err
		}
	}
	// A full sweep also covers rooms closed while LiveKit was unreachable.
	rows, _ := s.DB.Query(ctx, `
		select r.id, r.status = 'active' and r.expires_at <= now(),
		       exists (select from speaker_leases l where l.room_id = r.id and l.expires_at <= now())
		from rooms r
		where (r.status = 'active' and (r.expires_at <= now()
		       or exists (select from speaker_leases l where l.room_id = r.id and l.expires_at <= now())))
		   or ($1 and (r.status = 'active' or r.closed_at > now() - interval '1 hour'))`, full)
	type due struct {
		ID             string
		Expired, Lease bool
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[due])
	if err != nil {
		return err
	}
	var errs []error
	for _, d := range list {
		switch {
		case d.Expired:
			err = s.closeRoom(ctx, d.ID, nil)
		case d.Lease:
			err = s.mutate(ctx, d.ID, false, func(tx pgx.Tx, _ Room) error { return dropExpiredLeases(ctx, tx, d.ID) })
		default:
			err = s.Reconcile(ctx, d.ID)
		}
		if err != nil && !errors.Is(err, errRoomClosed) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (s *Service) closeRoom(ctx context.Context, roomID string, actor *string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		room, err := lockRoom(ctx, tx, roomID)
		if err != nil {
			return err
		}
		if room.Status != "active" {
			return errRoomClosed
		}
		for _, sql := range []string{
			`update rooms set status = 'closed', closed_at = now() where id = $1`,
			`update invitations set revoked_at = now() where room_id = $1 and revoked_at is null`,
			`delete from speaker_leases where room_id = $1`,
		} {
			if _, err := tx.Exec(ctx, sql, roomID); err != nil {
				return err
			}
		}
		return audit(ctx, tx, roomID, actor, "room_closed", nil)
	})
	if err != nil {
		return err
	}
	if err := s.Reconcile(ctx, roomID); err != nil {
		slog.ErrorContext(ctx, "close media room", "room", roomID, "err", err)
	}
	return nil
}

type queryer interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func listMembers(ctx context.Context, q queryer, roomID string) ([]Member, error) {
	rows, _ := q.Query(ctx, `select `+memberColumns+` from members m where m.room_id = $1 and m.status = 'active' order by m.joined_at, m.id`, roomID)
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Member])
}

func audit(ctx context.Context, tx pgx.Tx, roomID string, actor *string, event string, metadata map[string]any) error {
	if metadata == nil {
		metadata = map[string]any{}
	}
	_, err := tx.Exec(ctx, `insert into audit_events (room_id, actor_member_id, event_type, metadata) values ($1, $2, $3, $4)`,
		roomID, actor, event, metadata)
	return err
}

func isUniqueViolation(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}
