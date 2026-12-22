package rooms

import (
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	"vyracom/services/api/internal/auth"
)

const sessionCookie = "session"

var requestDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
	Name: "vyracom_http_request_duration_seconds",
	Help: "API latency by route and status.",
}, []string{"route", "status"})

type Config struct {
	LiveKitURL   string // signaling URL given to browsers
	SecureCookie bool
	TrustProxy   bool // take the client address from the last X-Forwarded-For entry
	JoinLimit    int  // room creations and redemptions per address each minute
}

func invalid(message string) *Error { return &Error{400, "invalid_request", message} }

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

func fail(w http.ResponseWriter, r *http.Request, err error) {
	var e *Error
	if !errors.As(err, &e) {
		slog.ErrorContext(r.Context(), "request failed", "request_id", w.Header().Get("X-Request-Id"), "err", err)
		e = &Error{500, "internal", "Something went wrong. Try again."}
	}
	reply(w, e.Status, map[string]*Error{"error": e})
}

func decode(w http.ResponseWriter, r *http.Request, v any) error {
	if t, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); t != "application/json" {
		return &Error{415, "unsupported_media_type", "Send JSON."}
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil {
		return invalid("The request body is not valid.")
	}
	return nil
}

func cleanText(field, s string, max int) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || utf8.RuneCountInString(s) > max || strings.ContainsFunc(s, unicode.IsControl) {
		return "", invalid(field + " must be 1 to " + strconv.Itoa(max) + " characters.")
	}
	return s, nil
}

func oneOf(v string, allowed ...string) bool { return slices.Contains(allowed, v) }

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) { w.status = code; w.ResponseWriter.WriteHeader(code) }

func observe(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start, sw, id := time.Now(), &statusWriter{w, 200}, uuid.NewString()
		w.Header().Set("X-Request-Id", id)
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(sw, r)
		requestDuration.WithLabelValues(r.Pattern, strconv.Itoa(sw.status)).Observe(time.Since(start).Seconds())
		slog.InfoContext(r.Context(), "request", "request_id", id, "route", r.Pattern, "status", sw.status, "ms", time.Since(start).Milliseconds())
	})
}

// Handler returns the versioned REST API.
func (s *Service) Handler(cfg Config) http.Handler {
	mux := http.NewServeMux()
	limiter := &auth.Limiter{Max: cfg.JoinLimit}

	limited := func(r *http.Request) error {
		host := r.RemoteAddr
		if cfg.TrustProxy {
			// Only the last entry was written by our own proxy.
			xff := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
			host = strings.TrimSpace(xff[len(xff)-1])
		}
		addr, err := netip.ParseAddr(host)
		if err != nil {
			if ap, err := netip.ParseAddrPort(host); err == nil {
				addr = ap.Addr()
			}
		}
		if !limiter.Allow(addr) {
			return &Error{429, "rate_limited", "Too many attempts. Wait a minute and try again."}
		}
		return nil
	}

	joined := func(w http.ResponseWriter, r *http.Request, j Joined, err error) {
		if err != nil {
			fail(w, r, err)
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name: sessionCookie, Value: j.Session, Path: "/v1/rooms/" + j.RoomID, MaxAge: int(roomTTL.Seconds()),
			HttpOnly: true, Secure: cfg.SecureCookie, SameSite: http.SameSiteStrictMode,
		})
		reply(w, 201, j)
	}

	// member registers a route that requires a valid session for the room in the path.
	member := func(pattern string, h func(http.ResponseWriter, *http.Request, Actor) error) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			for _, name := range []string{"id", "memberId", "leaseId"} {
				if v := r.PathValue(name); v != "" && uuid.Validate(v) != nil {
					fail(w, r, &Error{404, "not_found", "Not found."})
					return
				}
			}
			var session string
			if c, err := r.Cookie(sessionCookie); err == nil {
				session = c.Value
			}
			a, err := s.authenticate(r.Context(), r.PathValue("id"), session)
			if err == nil {
				err = h(w, r, a)
			}
			if err != nil {
				fail(w, r, err)
			}
		})
	}
	done := func(w http.ResponseWriter, err error) error {
		if err == nil {
			w.WriteHeader(204)
		}
		return err
	}

	mux.HandleFunc("POST /v1/rooms", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Title, DisplayName, Mode string }
		err := limited(r)
		if err == nil {
			err = decode(w, r, &in)
		}
		if err == nil {
			in.Title, err = cleanText("Ride name", in.Title, 60)
		}
		if err == nil {
			in.DisplayName, err = cleanText("Your name", in.DisplayName, 32)
		}
		if err == nil && !oneOf(in.Mode, "open", "moderated", "announcement") {
			err = invalid("Unknown mode.")
		}
		if err != nil {
			fail(w, r, err)
			return
		}
		j, err := s.CreateRoom(r.Context(), in.Title, in.DisplayName, in.Mode, r.Header.Get("Idempotency-Key"))
		joined(w, r, j, err)
	})

	mux.HandleFunc("POST /v1/invitations/redeem", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Invitation, DisplayName string }
		err := limited(r)
		if err == nil {
			err = decode(w, r, &in)
		}
		if err == nil {
			in.DisplayName, err = cleanText("Your name", in.DisplayName, 32)
		}
		if err != nil {
			fail(w, r, err)
			return
		}
		j, err := s.Redeem(r.Context(), strings.TrimSpace(in.Invitation), in.DisplayName, r.Header.Get("Idempotency-Key"))
		joined(w, r, j, err)
	})

	member("GET /v1/rooms/{id}", func(w http.ResponseWriter, r *http.Request, a Actor) error {
		members, err := listMembers(r.Context(), s.DB, a.Room.ID)
		if err != nil {
			return err
		}
		leases, err := listLeases(r.Context(), s.DB, a.Room.ID)
		if err != nil {
			return err
		}
		reply(w, 200, struct {
			Room
			MemberID     string   `json:"memberId"`
			Members      []Member `json:"members"`
			Leases       []Lease  `json:"leases"`
			SpeakerSlots int      `json:"speakerSlots"`
		}{a.Room, a.ID, members, leases, speakerSlots})
		return nil
	})

	member("POST /v1/rooms/{id}/connection-token", func(w http.ResponseWriter, r *http.Request, a Actor) error {
		leases, err := listLeases(r.Context(), s.DB, a.Room.ID)
		if err != nil {
			return err
		}
		leased := slices.ContainsFunc(leases, func(l Lease) bool { return l.MemberID == a.ID })
		if err := s.Media.EnsureRoom(r.Context(), a.Room.MediaName); err != nil {
			slog.ErrorContext(r.Context(), "ensure media room", "room", a.Room.ID, "err", err)
			return errMediaDown
		}
		token, err := s.Media.Token(a.Room.MediaName, a.ID, a.DisplayName, canPublish(a.Room.Mode, a.Member, leased))
		if err != nil {
			return err
		}
		reply(w, 200, map[string]string{"url": cfg.LiveKitURL, "token": token})
		return nil
	})

	member("POST /v1/rooms/{id}/invitations", func(w http.ResponseWriter, r *http.Request, a Actor) error {
		inv, err := s.RotateInvitation(r.Context(), a)
		if err == nil {
			reply(w, 201, inv)
		}
		return err
	})

	member("PATCH /v1/rooms/{id}/policy", func(w http.ResponseWriter, r *http.Request, a Actor) error {
		var in PolicyChange
		if err := decode(w, r, &in); err != nil {
			return err
		}
		if in.Mode != nil && !oneOf(*in.Mode, "open", "moderated", "announcement") {
			return invalid("Unknown mode.")
		}
		return done(w, s.UpdatePolicy(r.Context(), a, in))
	})

	member("POST /v1/rooms/{id}/speaker-leases", func(w http.ResponseWriter, r *http.Request, a Actor) error {
		l, err := s.AcquireLease(r.Context(), a)
		if err == nil {
			reply(w, 200, l)
		}
		return err
	})

	member("DELETE /v1/rooms/{id}/speaker-leases/{leaseId}", func(w http.ResponseWriter, r *http.Request, a Actor) error {
		return done(w, s.ReleaseLease(r.Context(), a, r.PathValue("leaseId")))
	})

	member("PATCH /v1/rooms/{id}/members/{memberId}", func(w http.ResponseWriter, r *http.Request, a Actor) error {
		var in MemberChange
		if err := decode(w, r, &in); err != nil {
			return err
		}
		if in.Role != nil && !oneOf(*in.Role, "moderator", "leader", "rider") {
			return invalid("Unknown role.")
		}
		return done(w, s.UpdateMember(r.Context(), a, r.PathValue("memberId"), in))
	})

	member("DELETE /v1/rooms/{id}/members/{memberId}", func(w http.ResponseWriter, r *http.Request, a Actor) error {
		return done(w, s.RemoveMember(r.Context(), a, r.PathValue("memberId")))
	})

	member("DELETE /v1/rooms/{id}", func(w http.ResponseWriter, r *http.Request, a Actor) error {
		if a.Role != "owner" {
			return errForbidden
		}
		return done(w, s.closeRoom(r.Context(), a.Room.ID, &a.ID))
	})

	mux.HandleFunc("POST /v1/webhooks/livekit", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		name, err := s.Media.WebhookRoom(r)
		if err != nil {
			fail(w, r, &Error{401, "invalid_signature", "The webhook signature is not valid."})
			return
		}
		// The event only says that something happened. Current state is read back, so order and repeats do not matter.
		var id string
		err = s.DB.QueryRow(r.Context(), `select id from rooms where media_name = $1`, name).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			w.WriteHeader(204)
			return
		}
		if err == nil {
			err = s.Reconcile(r.Context(), id)
		}
		if err != nil {
			fail(w, r, err)
			return
		}
		w.WriteHeader(204)
	})

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := s.DB.Ping(r.Context()); err != nil {
			fail(w, r, err)
			return
		}
		w.WriteHeader(204)
	})

	csrf := http.NewCrossOriginProtection()
	csrf.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fail(w, r, &Error{403, "cross_origin", "Cross-origin requests are not allowed."})
	}))
	return observe(csrf.Handler(mux))
}
