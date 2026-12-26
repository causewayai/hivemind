// Package memadmin serves memapi over the daemon's loopback listener.
package memadmin

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strconv"

	"github.com/causewayai/hivemind/internal/memapi"
	"github.com/causewayai/hivemind/internal/store"
)

const defaultLimit = 50

type handler struct{ store *store.Store }

// NewHandler serves the memory API from s.
func NewHandler(s *store.Store) http.Handler {
	h := handler{store: s}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+memapi.Path, h.list)
	mux.HandleFunc("GET "+memapi.Path+"/{id}", h.show)
	return guard(mux)
}

// guard refuses anything a web page could send: a rebound Host name, a request
// with an Origin, or one without the header hivemind sets.
func guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(memapi.Header, "1")
		host, _, err := net.SplitHostPort(r.Host)
		ip := net.ParseIP(host)
		_, hasOrigin := r.Header["Origin"]
		if err != nil || (host != "localhost" && (ip == nil || !ip.IsLoopback())) ||
			hasOrigin || r.Header.Get(memapi.Header) == "" {
			http.Error(w, "request not allowed", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h handler) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		limit = defaultLimit
	}
	var (
		entries []*store.MemoryEntry
		err     error
	)
	if text := q.Get("q"); text != "" {
		entries, err = h.store.Search(store.SearchInput{
			Text: text, AllSessions: true, Scope: q.Get("scope"), Project: q.Get("project"),
			Source: q.Get("source"), Tags: q["tag"], TopK: limit,
		})
	} else {
		entries, err = h.store.ListMemories(store.ListFilter{
			Scope: q.Get("scope"), Project: q.Get("project"),
			Source: q.Get("source"), Tags: q["tag"], Limit: limit,
		})
	}
	if entries == nil {
		entries = []*store.MemoryEntry{}
	}
	reply(w, entries, err)
}

func (h handler) show(w http.ResponseWriter, r *http.Request) {
	entry, err := h.find(r.PathValue("id"))
	reply(w, entry, err)
}

func (h handler) find(prefix string) (*store.MemoryEntry, error) {
	id, err := h.store.ResolveID(prefix)
	if err != nil {
		return nil, err
	}
	return h.store.GetMemory(id)
}

func reply(w http.ResponseWriter, v any, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.Is(err, store.ErrAmbiguous):
		http.Error(w, err.Error(), http.StatusConflict)
	case err != nil:
		http.Error(w, err.Error(), http.StatusInternalServerError)
	default:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
}
