package plugin

import (
	"container/list"
	"encoding/json"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"cpa-key-policy/internal/policy"
)

// Runtime observations are scoped to an authenticated Key Policy identity. A
// route can need a different account for a different provider/model; the same
// session using one account on several routes contributes only one load unit.
type poolSession struct {
	key string
	id  string
}

type poolRoute struct {
	provider string
	model    string
}

type sessionLease struct {
	session   poolSession
	route     poolRoute
	account   string
	lastSeen  time.Time
	confirmed bool
	element   *list.Element
	pending   map[poolRequest]struct{}
}

type poolRequest struct{ scope, id string }

type poolBalancer struct {
	mu        sync.Mutex
	ttl       time.Duration
	started   time.Time
	now       func() time.Time
	sessions  map[poolSession]map[poolRoute]*sessionLease
	accounts  map[string]map[poolSession]int
	requests  map[poolRequest]*sessionLease
	byRecency list.List
}

func (b *poolBalancer) configure(ttl time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ttl == ttl {
		return
	}
	if b.now == nil {
		b.now = time.Now
	}
	if b.ttl == 0 || ttl == 0 {
		b.started = b.now()
		b.sessions = make(map[poolSession]map[poolRoute]*sessionLease)
		b.accounts = make(map[string]map[poolSession]int)
		b.requests = make(map[poolRequest]*sessionLease)
		b.byRecency.Init()
	}
	b.ttl = ttl
}

func explicitPoolSession(headers http.Header) string {
	// Codex sends Thread-Id and Session-Id, DSH sends session_id. Header map
	// keys are not always canonical after they cross the plugin ABI.
	for _, name := range []string{"Thread-Id", "Thread_id", "X-Thread-Id", "X-Claude-Code-Session-Id", "Session-Id", "Session_id", "X-Session-Id", "X-Conversation-Id", "X-Http-Session-Id"} {
		for k, vs := range headers {
			if strings.EqualFold(k, name) && len(vs) != 0 {
				if value := strings.TrimSpace(vs[0]); value != "" && len(value) <= 256 && !strings.ContainsAny(value, "\x00\r\n") {
					return value
				}
			}
		}
	}
	return ""
}

// UUIDv7's 48-bit Unix-millisecond timestamp distinguishes new Codex/DSH
// threads during a hot upgrade. All opaque or older identifiers are treated
// conservatively until pre-upgrade host leases could no longer be live.
func createdSince(id string, start, now time.Time) bool {
	if len(id) != 36 || id[8] != '-' || id[13] != '-' || id[18] != '-' || id[23] != '-' || id[14] != '7' {
		return false
	}
	for i, c := range id {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			continue
		}
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	ms, err := strconv.ParseInt(id[:8]+id[9:13], 16, 64)
	return err == nil && ms > start.UnixMilli() && ms <= now.UnixMilli()
}

func (b *poolBalancer) expire(now time.Time) {
	for front := b.byRecency.Front(); front != nil; front = b.byRecency.Front() {
		lease := front.Value.(*sessionLease)
		if now.Sub(lease.lastSeen) < b.ttl {
			return
		}
		b.remove(lease)
	}
}

func (b *poolBalancer) remove(l *sessionLease) {
	for request := range l.pending {
		delete(b.requests, request)
	}
	if l.element != nil {
		b.byRecency.Remove(l.element)
		l.element = nil
	}
	routes := b.sessions[l.session]
	delete(routes, l.route)
	if len(routes) == 0 {
		delete(b.sessions, l.session)
	}
	if l.account != "" {
		refs := b.accounts[l.account]
		refs[l.session]--
		if refs[l.session] == 0 {
			delete(refs, l.session)
		}
		if len(refs) == 0 {
			delete(b.accounts, l.account)
		}
	}
}

func (b *poolBalancer) bind(l *sessionLease, account string) {
	l.account = account
	refs := b.accounts[account]
	if refs == nil {
		refs = make(map[poolSession]int)
		b.accounts[account] = refs
	}
	refs[l.session]++
}

func (b *poolBalancer) leastLoad(eligible []SchedulerAuthCandidate, session poolSession) string {
	choice := ""
	var minLoad, priority, ties int
	for _, c := range eligible {
		refs := b.accounts[c.ID]
		load := len(refs)
		// A compatible route for this session already occupies this account.
		if refs[session] != 0 {
			load = -1
		}
		if choice == "" || load < minLoad || (load == minLoad && c.Priority > priority) {
			choice, minLoad, priority, ties = c.ID, load, c.Priority, 1
		} else if load == minLoad && c.Priority == priority {
			ties++
			if rand.IntN(ties) == 0 {
				choice = c.ID
			}
		}
	}
	return choice
}

// Only idle leases are on the expiry queue. In-flight streams hold a lease;
// the host's terminal callback starts the idle TTL even for a very long turn.
func (b *poolBalancer) finish(request poolRequest) {
	l := b.requests[request]
	if l == nil {
		return
	}
	delete(l.pending, request)
	delete(b.requests, request)
	if len(l.pending) != 0 {
		return
	}
	if !l.confirmed {
		b.remove(l)
		return
	}
	l.lastSeen = b.now()
	l.element = b.byRecency.PushBack(l)
}

func (b *poolBalancer) trackRequest(id poolRequest, lease *sessionLease) {
	if prev := b.requests[id]; prev != nil && prev != lease {
		b.finish(id)
	}
	if lease.element != nil {
		b.byRecency.Remove(lease.element)
		lease.element = nil
	}
	b.requests[id] = lease
	lease.pending[id] = struct{}{}
}

// pick reserves and increments load under one lock: concurrent cold requests
// see each other's reservations before either upstream has started streaming.
// Returning an empty choice delegates to normal CPA affinity within this pool.
func (b *poolBalancer) pick(key string, req SchedulerPickRequest, eligible []SchedulerAuthCandidate) string {
	sid := explicitPoolSession(http.Header(req.Options.Headers))
	request, _ := req.Options.Metadata["request_id"].(string)
	countOnly, _ := req.Options.Metadata["_count_tokens_operation"].(bool)
	if sid == "" || request == "" || countOnly || len(eligible) == 0 {
		return ""
	}
	provider := strings.ToLower(strings.TrimSpace(req.Provider))
	if provider == "" {
		provider = strings.ToLower(strings.Join(req.Providers, ","))
	}
	route := poolRoute{provider, strings.ToLower(req.Model)}
	session := poolSession{key, sid}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ttl <= 0 {
		return ""
	}
	now := b.now()
	b.expire(now)
	l := b.sessions[session][route]
	knownRoute := l != nil && l.account != ""
	if l != nil && l.account != "" {
		matched := false
		for _, c := range eligible {
			if c.ID == l.account {
				matched = true
				break
			}
		}
		if !matched {
			// The host excluded the old account (e.g. retry/cooldown), or its
			// permissions changed. Late callbacks for it cannot restore it.
			b.remove(l)
			l = nil
		}
	}
	if l == nil {
		l = &sessionLease{session: session, route: route, pending: make(map[poolRequest]struct{})}
		if b.sessions[session] == nil {
			b.sessions[session] = make(map[poolRoute]*sessionLease)
		}
		b.sessions[session][route] = l
		parent, _ := req.Options.Metadata["parent_session_id"].(string)
		pinned, _ := req.Options.Metadata["pinned_auth_id"].(string)
		h := http.Header(req.Options.Headers)
		parentDirected := parent != "" || pinned != "" || h.Get("X-Codex-Parent-Thread-Id") != "" || h.Get("X-Parent-Session-Id") != "" || h.Get("X-Claude-Code-Parent-Agent-Id") != "" || h.Get("X-OpenAI-Subagent") != ""
		if !parentDirected && (knownRoute || !now.Before(b.started.Add(b.ttl)) || createdSince(sid, b.started, now)) {
			b.bind(l, b.leastLoad(eligible, session))
		}
	}
	scope, _ := req.Options.Metadata["caller_scope"].(string)
	b.trackRequest(poolRequest{scope, request}, l)
	return l.account
}

// selected runs synchronously after CPA chooses the credential, before the
// upstream request. During migration this adopts CPA's real existing choice.
// Only pending scheduler-owned reservations can be confirmed.
func (b *poolBalancer) selected(request poolRequest, account string) {
	if request.id == "" || account == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	l := b.requests[request]
	if l == nil || (l.account != "" && l.account != account) {
		return
	}
	if l.account == "" {
		b.bind(l, account)
	}
	l.confirmed = true
}

func (b *poolBalancer) complete(request poolRequest) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.finish(request)
}

// Remove the occupancy of a revoked key or removed pool member immediately.
func (b *poolBalancer) revoke(key string, pool *policy.AccountPool, enabled bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for sid, routes := range b.sessions {
		if sid.key != key {
			continue
		}
		for _, l := range routes {
			if !enabled || !pool.Allows(l.account) {
				b.remove(l)
			}
		}
	}
}

// CPA's request IDs are host-generated per inbound request. The after-auth phase
// carries the credential actually selected, synchronously, before upstream I/O.
// These hooks request no body and never change any payload or headers.
func (a *App) observeBinding(method string, raw []byte) ([]byte, error) {
	var req struct {
		RequestID   string
		CallerScope string
		Metadata    map[string]any
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, err
	}
	scope, _ := req.Metadata["caller_scope"].(string)
	if scope == "" {
		scope = req.CallerScope
	}
	id := poolRequest{scope, req.RequestID}
	if method == "request.complete" {
		a.balancer.complete(id)
	} else {
		actual, _ := req.Metadata["selected_auth_id"].(string)
		a.balancer.selected(id, actual)
	}
	return OKEnvelope(struct{}{})
}
