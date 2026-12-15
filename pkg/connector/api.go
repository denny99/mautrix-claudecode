package connector

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// RowSink nimmt Zeilen aus der API an (der Client des Logins; in Tests eine Attrappe).
type RowSink interface {
	HandleRows(ctx context.Context, rows []Row) error
	// Delivered meldet, dass der Mod diese Matrix-Nachrichten abgeholt hat (Lesebestätigung).
	Delivered(msgs []InboxMessage)
}

// API ist die HTTP-Schnittstelle für den Mod. Jeder Aufruf braucht "Authorization: Bearer <token>".
//
//	POST /api/v1/rows    {"rows":[Row…]}             → {"accepted":n}
//	GET  /api/v1/inbox?session=<id>[&session=…]&after=<seq>&boot=<b>&wait=<s>
//	                                                → {"boot":…,"cursor":…,"messages":[…]}
//	GET  /api/v1/health                             → {"ok":true,"logged_in":bool}
type API struct {
	TokenHash [32]byte
	Inbox     *Inbox
	// Sink liefert den Empfänger der Zeilen; nil = noch kein Login.
	Sink    func(ctx context.Context) (RowSink, error)
	MaxWait time.Duration
}

const maxBody = 2 << 20

func NewAPI(token string, inbox *Inbox, sink func(ctx context.Context) (RowSink, error)) *API {
	return &API{TokenHash: sha256.Sum256([]byte(token)), Inbox: inbox, Sink: sink, MaxWait: 50 * time.Second}
}

func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/rows", a.handleRows)
	mux.HandleFunc("GET /api/v1/inbox", a.handleInbox)
	mux.HandleFunc("GET /api/v1/health", a.handleHealth)
	return a.auth(mux)
}

func (a *API) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		h := sha256.Sum256([]byte(strings.TrimSpace(tok)))
		if !ok || subtle.ConstantTimeCompare(h[:], a.TokenHash[:]) != 1 {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *API) handleRows(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Rows []Row `json:"rows"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, maxBody))
	if err := dec.Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad json: " + err.Error()})
		return
	}
	if len(body.Rows) == 0 || len(body.Rows) > 200 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "rows: 1 bis 200 Zeilen"})
		return
	}
	for i := range body.Rows {
		if err := body.Rows[i].Validate(); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "row " + strconv.Itoa(i) + ": " + err.Error()})
			return
		}
	}
	sink, err := a.Sink(r.Context())
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
		return
	}
	if err := sink.HandleRows(r.Context(), body.Rows); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"accepted": len(body.Rows)})
}

func (a *API) handleInbox(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	sessions := map[string]bool{}
	for _, raw := range q["session"] {
		for _, part := range strings.Split(raw, ",") {
			if part = strings.TrimSpace(part); part == "" {
				continue
			}
			sid, err := NormalizeSessionID(part)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			sessions[sid] = true
		}
	}
	after, _ := strconv.ParseUint(q.Get("after"), 10, 64)
	wait := time.Duration(0)
	if s, err := strconv.Atoi(q.Get("wait")); err == nil && s > 0 {
		wait = min(time.Duration(s)*time.Second, a.MaxWait)
	}
	msgs, cursor := a.Inbox.Poll(r.Context(), sessions, q.Get("boot"), after, wait)
	if msgs == nil {
		msgs = []InboxMessage{}
	}
	if len(msgs) > 0 {
		if sink, err := a.Sink(r.Context()); err == nil {
			sink.Delivered(msgs)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"boot": a.Inbox.Boot(), "cursor": cursor, "messages": msgs})
}

func (a *API) handleHealth(w http.ResponseWriter, r *http.Request) {
	_, err := a.Sink(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "logged_in": err == nil})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// ErrNoLogin: die API kennt noch keinen Login (matrix_user fehlt oder Bridge startet noch).
var ErrNoLogin = errors.New("kein Login für network.matrix_user")
