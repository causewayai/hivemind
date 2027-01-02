// Package memadmin serves memapi over the daemon's loopback listener.
package memadmin

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/causewayai/hivemind/internal/embedding"
	"github.com/causewayai/hivemind/internal/memapi"
	"github.com/causewayai/hivemind/internal/semantic"
	"github.com/causewayai/hivemind/internal/store"
)

const (
	defaultLimit = 50
	maxBody      = 1 << 20
)

type handler struct {
	store *store.Store
	index semantic.Index
}

// NewHandler serves the memory API from s. embedder may be nil, to search by
// keyword only.
func NewHandler(s *store.Store, embedder embedding.Provider) http.Handler {
	h := handler{store: s, index: semantic.Index{Store: s, Embedder: embedder}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+memapi.Path, h.list)
	mux.HandleFunc("GET "+memapi.Path+"/{id}", h.show)
	mux.HandleFunc("POST "+memapi.Path, h.add)
	mux.HandleFunc("POST "+memapi.Path+"/{id}/tags", h.tag)
	mux.HandleFunc("POST "+memapi.Path+"/{id}/promote", h.promote)
	mux.HandleFunc("DELETE "+memapi.Path+"/{id}", h.remove)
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
		entries, err = h.index.Search(r.Context(), store.SearchInput{
			Text: text, AllSessions: true, Scope: q.Get("scope"), Project: q.Get("project"),
			Source: q.Get("source"), Tags: q["tag"], TopK: limit,
			SourceType: q.Get("source_type"),
		})
	} else {
		entries, err = h.store.ListMemories(store.ListFilter{
			Scope: q.Get("scope"), Project: q.Get("project"),
			Source: q.Get("source"), Tags: q["tag"], Limit: limit,
			SourceType: q.Get("source_type"),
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

func (h handler) add(w http.ResponseWriter, r *http.Request) {
	var in memapi.NewEntry
	if !decode(w, r, &in) {
		return
	}
	if strings.TrimSpace(in.Content) == "" {
		http.Error(w, "content is empty", http.StatusBadRequest)
		return
	}
	entry, err := h.store.CreateMemory(store.CreateMemoryInput{
		Content: in.Content, Scope: "user", Source: "cli", SourceType: "harness",
		Project: in.Project, Tags: in.Tags,
	})
	if err == nil {
		h.index.Add(r.Context(), entry)
	}
	reply(w, entry, err)
}

func (h handler) tag(w http.ResponseWriter, r *http.Request) {
	var in memapi.TagEdit
	if !decode(w, r, &in) {
		return
	}
	h.change(w, r, func(id string) error { return h.store.EditTags(id, in.Add, in.Remove) })
}

func (h handler) promote(w http.ResponseWriter, r *http.Request) {
	h.change(w, r, h.store.Promote)
}

func (h handler) remove(w http.ResponseWriter, r *http.Request) {
	entry, err := h.findForChange(r.PathValue("id"))
	if err == nil {
		err = h.store.DeleteMemory(entry.ID)
	}
	reply(w, entry, err)
}

// change applies f to the entry named in the path and replies with the result.
func (h handler) change(w http.ResponseWriter, r *http.Request, f func(id string) error) {
	entry, err := h.findForChange(r.PathValue("id"))
	if err == nil {
		err = f(entry.ID)
	}
	if err == nil {
		entry, err = h.store.GetMemory(entry.ID)
	}
	reply(w, entry, err)
}

// findForChange is find for requests that alter an entry, where a very short
// prefix is too easy to get wrong.
func (h handler) findForChange(prefix string) (*store.MemoryEntry, error) {
	if len(prefix) < memapi.MinChangeID {
		return nil, errShortID
	}
	return h.find(prefix)
}

var errShortID = fmt.Errorf("give at least %d characters of the id", memapi.MinChangeID)

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(v); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return false
	}
	return true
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
	case errors.Is(err, errShortID):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, store.ErrAmbiguous), errors.Is(err, store.ErrExists):
		http.Error(w, err.Error(), http.StatusConflict)
	case err != nil:
		http.Error(w, err.Error(), http.StatusInternalServerError)
	default:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
}
