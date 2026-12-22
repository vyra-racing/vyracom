package rooms

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"vyracom/migrations"
	"vyracom/services/api/internal/auth"
	"vyracom/services/api/internal/livekit"
)

var db *pgxpool.Pool

func TestMain(m *testing.M) {
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		fmt.Fprintln(os.Stderr, "TEST_DATABASE_URL is not set, run tests/db.sh")
		os.Exit(1)
	}
	os.Exit(func() int {
		ctx := context.Background()
		check := func(err error) {
			if err != nil {
				panic(err)
			}
		}
		admin, err := pgx.Connect(ctx, base)
		check(err)
		defer admin.Close(ctx)
		// Each run gets its own database, so tests never touch existing data.
		name := "vyracom_test_" + strings.ToLower(auth.NewCode())
		_, err = admin.Exec(ctx, "create database "+name)
		check(err)
		defer admin.Exec(ctx, "drop database "+name+" with (force)")
		u, err := url.Parse(base)
		check(err)
		u.Path = "/" + name
		db, err = pgxpool.New(ctx, u.String())
		check(err)
		defer db.Close()
		check(migrations.Apply(ctx, db))
		check(migrations.Apply(ctx, db)) // a second start must be a no-op
		return m.Run()
	}())
}

// fakeMedia records what LiveKit would hold for one room.
type fakeMedia struct {
	mu         sync.Mutex
	present    map[string]bool // identity to publish permission
	peak       int             // most simultaneous publishers seen
	down       bool
	deleted    bool
	tokenGrant bool
}

func (f *fakeMedia) err() error {
	if f.down {
		return errors.New("livekit is down")
	}
	return nil
}
func (f *fakeMedia) EnsureRoom(context.Context, string) error              { return f.err() }
func (f *fakeMedia) DeleteRoom(context.Context, string) error              { f.deleted = true; return f.err() }
func (f *fakeMedia) SetRoomMetadata(context.Context, string, string) error { return f.err() }
func (f *fakeMedia) Participants(context.Context, string) (out []livekit.Participant, _ error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, p := range f.present {
		out = append(out, livekit.Participant{Identity: id, CanPublish: p})
	}
	return out, f.err()
}
func (f *fakeMedia) SetCanPublish(_ context.Context, _, id string, ok bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.present[id] = ok
	f.peak = max(f.peak, f.publishers())
	return f.err()
}
func (f *fakeMedia) RemoveParticipant(_ context.Context, _, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.present, id)
	return f.err()
}
func (f *fakeMedia) Token(_, _, _ string, canPublish bool) (string, error) {
	f.tokenGrant = canPublish
	return "jwt", nil
}
func (f *fakeMedia) WebhookRoom(r *http.Request) (string, error) {
	if r.Header.Get("Authorization") != "valid" {
		return "", errors.New("bad signature")
	}
	return r.Header.Get("Room"), nil
}
func (f *fakeMedia) publishers() (n int) {
	for _, p := range f.present {
		if p {
			n++
		}
	}
	return
}

type app struct {
	*testing.T
	svc   *Service
	media *fakeMedia
	h     http.Handler
}

func newApp(t *testing.T) *app {
	media := &fakeMedia{present: map[string]bool{}}
	svc := &Service{DB: db, Media: media, Digest: auth.Digester("test-secret")}
	return &app{t, svc, media, svc.Handler(Config{LiveKitURL: "wss://x", SecureCookie: true, JoinLimit: 1000})}
}

type rider struct {
	RoomID, MemberID string
	Invitation       Invitation
	cookie           *http.Cookie
}

func (j *rider) path(suffix string) string { return "/v1/rooms/" + j.RoomID + suffix }

// call sends a request, decodes the reply into out and returns the error code, if any.
func (a *app) call(who *rider, method, path, body string, status int, out any, headers ...string) string {
	a.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	if who != nil && who.cookie != nil {
		r.AddCookie(who.cookie)
	}
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	if w.Code != status {
		a.Fatalf("%s %s: got %d %s, want %d", method, path, w.Code, w.Body, status)
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			a.Fatal(err)
		}
		if j, ok := out.(*rider); ok {
			j.cookie = w.Result().Cookies()[0]
		}
	}
	var e struct{ Error Error }
	json.NewDecoder(bytes.NewReader(w.Body.Bytes())).Decode(&e)
	return e.Error.Code
}

func (a *app) create(mode string) *rider {
	a.Helper()
	var j rider
	a.call(nil, "POST", "/v1/rooms", `{"title":"Alps","displayName":"Host","mode":"`+mode+`"}`, 201, &j)
	a.media.present[j.MemberID] = false
	return &j
}

func (a *app) join(secret string) *rider {
	a.Helper()
	var j rider
	a.call(nil, "POST", "/v1/invitations/redeem", `{"invitation":"`+secret+`","displayName":"Rider"}`, 201, &j)
	a.media.present[j.MemberID] = false
	return &j
}

func want(t *testing.T, got, expected any) {
	t.Helper()
	if got != expected {
		t.Fatalf("got %v, want %v", got, expected)
	}
}

func TestInvitations(t *testing.T) {
	a := newApp(t)
	host := a.create("open")
	c := host.cookie
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != host.path("") {
		t.Fatalf("weak cookie: %v", c)
	}
	code := host.Invitation.Code
	a.join(host.Invitation.Token)
	a.join(strings.ToLower(code[:4] + "-" + code[4:]))
	redeem := func(secret string, status int) string {
		t.Helper()
		return a.call(nil, "POST", "/v1/invitations/redeem", `{"invitation":"`+secret+`","displayName":"X"}`, status, nil)
	}
	want(t, redeem("WRONGCODE", 404), "invitation_invalid")
	want(t, redeem("", 404), "invitation_invalid")

	a.call(host, "PATCH", host.path("/policy"), `{"locked":true}`, 204, nil)
	want(t, redeem(host.Invitation.Token, 403), "room_locked")
	a.call(host, "PATCH", host.path("/policy"), `{"locked":false,"maxParticipants":3}`, 204, nil)
	want(t, redeem(host.Invitation.Token, 409), "room_full")
	a.call(host, "PATCH", host.path("/policy"), `{"maxParticipants":4}`, 204, nil)

	var fresh Invitation
	a.call(host, "POST", host.path("/invitations"), "", 201, &fresh)
	want(t, redeem(host.Invitation.Token, 404), "invitation_invalid")
	want(t, redeem(code, 404), "invitation_invalid")
	a.join(fresh.Token)

	db.Exec(t.Context(), `update invitations set code_expires_at = now() where room_id = $1`, host.RoomID)
	want(t, redeem(fresh.Code, 404), "invitation_invalid")
}

func TestCapacityHoldsUnderConcurrentJoins(t *testing.T) {
	a := newApp(t)
	host := a.create("open")
	a.call(host, "PATCH", host.path("/policy"), `{"maxParticipants":5}`, 204, nil)
	var wg sync.WaitGroup
	for range 15 {
		wg.Go(func() { a.svc.Redeem(context.Background(), host.Invitation.Token, "R", "") })
	}
	wg.Wait()
	members, err := listMembers(t.Context(), db, host.RoomID)
	want(t, err, nil)
	want(t, len(members), 5)
}

func TestIdempotentRetries(t *testing.T) {
	a := newApp(t)
	var one, two, three rider
	body := `{"title":"Alps","displayName":"Host","mode":"open"}`
	a.call(nil, "POST", "/v1/rooms", body, 201, &one, "Idempotency-Key", t.Name())
	a.call(nil, "POST", "/v1/rooms", body, 201, &two, "Idempotency-Key", t.Name())
	want(t, two.MemberID, one.MemberID)
	a.call(&two, "GET", two.path(""), "", 200, nil)

	body = `{"invitation":"` + two.Invitation.Token + `","displayName":"R"}`
	a.call(nil, "POST", "/v1/invitations/redeem", body, 201, &one, "Idempotency-Key", t.Name())
	a.call(nil, "POST", "/v1/invitations/redeem", body, 201, &three, "Idempotency-Key", t.Name())
	want(t, three.MemberID, one.MemberID)
}

func TestAuthorization(t *testing.T) {
	a := newApp(t)
	host, other := a.create("open"), a.create("open")
	plain, mod, mod2 := a.join(host.Invitation.Token), a.join(host.Invitation.Token), a.join(host.Invitation.Token)
	member := func(who *rider) string { return host.path("/members/" + who.MemberID) }
	a.call(host, "PATCH", member(mod), `{"role":"moderator"}`, 204, nil)
	a.call(host, "PATCH", member(mod2), `{"role":"moderator"}`, 204, nil)

	// The host of another room and anonymous callers get nothing.
	for _, who := range []*rider{other, {}} {
		a.call(who, "GET", host.path(""), "", 401, nil)
		a.call(who, "POST", host.path("/connection-token"), "", 401, nil)
		a.call(who, "DELETE", host.path(""), "", 401, nil)
	}
	for _, req := range [][3]string{
		{"POST", host.path("/invitations"), ""},
		{"PATCH", host.path("/policy"), `{"locked":true}`},
		{"PATCH", member(mod), `{"canSpeak":false}`},
		{"PATCH", member(plain), `{"role":"moderator"}`},
		{"DELETE", member(mod), ""},
		{"DELETE", host.path(""), ""},
	} {
		want(t, a.call(plain, req[0], req[1], req[2], 403, nil), "forbidden")
	}
	a.call(mod, "PATCH", member(plain), `{"canSpeak":false}`, 204, nil)
	a.call(mod, "PATCH", member(plain), `{"role":"leader"}`, 403, nil)
	a.call(mod, "PATCH", member(mod2), `{"canSpeak":false}`, 403, nil)
	a.call(mod, "DELETE", member(host), "", 403, nil)
	a.call(host, "DELETE", member(host), "", 403, nil)
	a.call(mod, "DELETE", host.path(""), "", 403, nil)
	a.call(host, "PATCH", member(plain), `{"role":"owner"}`, 400, nil)

	want(t, a.call(host, "DELETE", host.path(""), "", 403, nil, "Sec-Fetch-Site", "cross-site"), "cross_origin")
	a.call(nil, "POST", "/v1/webhooks/livekit", "{}", 401, nil)
}

func TestRemovalAndCloseRevokeAccess(t *testing.T) {
	a := newApp(t)
	host := a.create("open")
	gone, stays := a.join(host.Invitation.Token), a.join(host.Invitation.Token)
	a.call(gone, "POST", gone.path("/connection-token"), "", 200, nil)

	// Access ends in PostgreSQL even when LiveKit cannot be reached.
	a.media.down = true
	a.call(host, "DELETE", host.path("/members/"+gone.MemberID), "", 204, nil)
	a.call(gone, "POST", gone.path("/connection-token"), "", 401, nil)
	a.media.down = false

	// A removed rider who reconnects with an old token is evicted by the join webhook.
	a.media.present[gone.MemberID] = true
	var name string
	db.QueryRow(t.Context(), `select media_name from rooms where id = $1`, host.RoomID).Scan(&name)
	for range 2 {
		a.call(nil, "POST", "/v1/webhooks/livekit", "{}", 204, nil, "Authorization", "valid", "Room", name)
	}
	if _, ok := a.media.present[gone.MemberID]; ok {
		t.Fatal("removed rider is still connected")
	}
	a.call(nil, "POST", "/v1/webhooks/livekit", "{}", 204, nil, "Authorization", "valid", "Room", "unknown")

	a.call(host, "DELETE", host.path(""), "", 204, nil)
	want(t, a.media.deleted, true)
	want(t, a.call(stays, "POST", stays.path("/connection-token"), "", 410, nil), "room_closed")
	a.call(nil, "POST", "/v1/invitations/redeem", `{"invitation":"`+host.Invitation.Token+`","displayName":"X"}`, 404, nil)
}

func TestModesDecideWhoMaySpeak(t *testing.T) {
	a := newApp(t)
	host := a.create("open")
	leader, muted := a.join(host.Invitation.Token), a.join(host.Invitation.Token)
	a.call(host, "PATCH", host.path("/members/"+leader.MemberID), `{"role":"leader"}`, 204, nil)
	a.call(host, "PATCH", host.path("/members/"+muted.MemberID), `{"canSpeak":false}`, 204, nil)
	expect := func(h, l, m bool) {
		t.Helper()
		want(t, [3]bool{a.media.present[host.MemberID], a.media.present[leader.MemberID], a.media.present[muted.MemberID]}, [3]bool{h, l, m})
	}
	expect(true, true, false)
	a.call(muted, "POST", host.path("/connection-token"), "", 200, nil)
	want(t, a.media.tokenGrant, false)

	a.call(host, "PATCH", host.path("/members/"+muted.MemberID), `{"canSpeak":true}`, 204, nil)
	expect(true, true, true)
	a.call(host, "PATCH", host.path("/policy"), `{"mode":"announcement"}`, 204, nil)
	expect(true, true, false)
	a.call(host, "PATCH", host.path("/policy"), `{"mode":"moderated"}`, 204, nil)
	expect(false, false, false)
	a.call(host, "PATCH", host.path("/policy"), `{"mode":"open","maxParticipants":21}`, 400, nil)
}

func TestSpeakerLeases(t *testing.T) {
	a := newApp(t)
	host := a.create("moderated")
	riders := make([]*rider, 10)
	for i := range riders {
		riders[i] = a.join(host.Invitation.Token)
	}
	leases := host.path("/speaker-leases")

	var wg sync.WaitGroup
	var mu sync.Mutex
	granted := map[string]Lease{}
	for _, r := range riders {
		wg.Go(func() {
			actor, _ := a.svc.authenticate(context.Background(), r.RoomID, r.cookie.Value)
			if l, err := a.svc.AcquireLease(context.Background(), actor); err == nil {
				mu.Lock()
				granted[r.MemberID] = l
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	want(t, len(granted), speakerSlots)
	want(t, a.media.publishers(), speakerSlots)

	var holder, waiting *rider
	for _, r := range riders {
		if _, ok := granted[r.MemberID]; ok {
			holder = r
		} else {
			waiting = r
		}
	}
	want(t, a.call(waiting, "POST", leases, "", 409, nil), "no_slot")
	a.call(waiting, "DELETE", leases+"/"+granted[holder.MemberID].ID, "", 403, nil)

	var renewed Lease
	a.call(holder, "POST", leases, "", 200, &renewed)
	want(t, renewed.ID, granted[holder.MemberID].ID)

	// The host takes a slot without the limit ever being exceeded.
	a.call(host, "POST", leases, "", 200, nil)
	want(t, a.media.present[host.MemberID], true)
	want(t, a.media.publishers(), speakerSlots)
	want(t, a.media.peak, speakerSlots)

	// An expired lease loses its microphone.
	db.Exec(t.Context(), `update speaker_leases set expires_at = now() - interval '1 second' where room_id = $1`, host.RoomID)
	want(t, a.svc.sweep(t.Context(), false), nil)
	want(t, a.media.publishers(), 0)

	// No slot is granted unless LiveKit confirms it.
	a.media.down = true
	want(t, a.call(waiting, "POST", leases, "", 503, nil), "media_unavailable")
	a.media.down = false
	var n int
	db.QueryRow(t.Context(), `select count(*) from speaker_leases where room_id = $1`, host.RoomID).Scan(&n)
	want(t, n, 0)
}

func TestSweepClosesExpiredRooms(t *testing.T) {
	a := newApp(t)
	host := a.create("open")
	db.Exec(t.Context(), `update rooms set expires_at = now() where id = $1`, host.RoomID)
	want(t, a.svc.sweep(t.Context(), true), nil)
	want(t, a.call(host, "GET", host.path(""), "", 410, nil), "room_closed")
	db.Exec(t.Context(), `update rooms set closed_at = now() - interval '31 days' where id = $1`, host.RoomID)
	want(t, a.svc.sweep(t.Context(), true), nil)
	a.call(host, "GET", host.path(""), "", 401, nil)
}

func TestJoinRateLimit(t *testing.T) {
	a := newApp(t)
	a.h = a.svc.Handler(Config{TrustProxy: true, JoinLimit: 2})
	try := func(forwarded string, status int) {
		t.Helper()
		a.call(nil, "POST", "/v1/invitations/redeem", `{"invitation":"NOPE","displayName":"X"}`, status, nil, "X-Forwarded-For", forwarded)
	}
	try("1.1.1.1", 404)
	try("9.9.9.9, 1.1.1.1", 404)
	try("8.8.8.8, 1.1.1.1", 429) // a forged first entry does not help
	try("2.2.2.2", 404)
}
