package webfile

import (
	"container/list"
	"crypto/rand"
	"encoding/base64"
	"sync"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/usecase/codenav"
	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
)

// Grant cache capacity, expiration, and opaque token sizing constants.
const (
	defaultMaxGrants = 10_000
	defaultGrantTTL  = 24 * time.Hour
	tokenBytes       = 16
)

// grantScope distinguishes browser, review, host and read-only external grants.
type grantScope string

// Opening scopes preserved in grant provenance keys.
const (
	grantScopeExternal grantScope = "external"
	grantScopeReview   grantScope = "review"
	grantScopeHost     grantScope = "host"
	grantScopeProject  grantScope = "project"
)

// grantKey uniquely identifies a file grant within one origin and opening scope.
type grantKey struct {
	origin       web.FileOrigin    // Owner of the file grant.
	sessionID    mo.Option[string] // Selected member of a task review, if any.
	scope        grantScope        // Opening scope governing write admission and deduplication.
	path         string            // Resolved host path authorized by the grant.
	root         string            // Admitted checkout root for project-scoped grants.
	checkoutID   string            // Linked checkout selector for linked-worktree project grants.
	relativePath string            // Checkout-relative path, retained as an anchor for linked external grants.
}

// readOnly reports whether the grant permits inspection but not edits.
func (k grantKey) readOnly() bool { return k.scope == grantScopeExternal }

// navigationRoot excludes retained checkout anchors that cannot authorize discovery.
func (k grantKey) navigationRoot() string {
	if k.readOnly() {
		return ""
	}
	return k.root
}

// browserOwner reconstructs the browser admission identity for a project-scoped grant.
func (k grantKey) browserOwner() BrowserOpenOwner {
	kind := BrowserOwnerTask
	if k.origin.Kind == web.FileOriginProject {
		kind = BrowserOwnerProject
	}
	return BrowserOpenOwner{
		Kind:       kind,
		OwnerID:    k.origin.ID,
		WorktreeID: mo.EmptyableToOption(k.checkoutID),
	}
}

// linkedGrantOwner returns the checkout identity without probing the working directory.
func (k grantKey) linkedGrantOwner() mo.Option[liveworkspace.GrantOwner] {
	if k.checkoutID == "" {
		return mo.None[liveworkspace.GrantOwner]()
	}
	return mo.Some(liveworkspace.GrantOwner{
		ProjectKey: k.origin.ID,
		WorktreeID: k.checkoutID,
	})
}

// reviewSelection restores the task or session that authorized a working-diff target.
func (k grantKey) reviewSelection() codenav.Selection {
	return codenav.Selection{
		Token:      "",
		TaskID:     k.origin.ID,
		SessionID:  k.sessionID,
		ProjectKey: "",
		WorktreeID: mo.None[string](),
		Root:       k.root,
		Path:       k.relativePath,
	}
}

// grant binds an opaque token and expiration timestamp to one grantKey.
type grant struct {
	key       grantKey  // Origin and host path covered by this grant.
	token     string    // Opaque URL-safe token handed to web clients.
	expiresAt time.Time // Expiration deadline after which the token is rejected.
}

// Both indexes and the recency list change under a single lock.
// Only transcript projection can extend a grant's lifetime.
type grantStore struct {
	mu            sync.Mutex                 // Guards order, byToken, and byKey mutations.
	order         list.List                  // Recency list ordered from most to least recently used.
	byToken       map[string]*list.Element   // Lookup index from opaque token to list element.
	byKey         map[grantKey]*list.Element // Lookup index from origin/path key to list element.
	maxGrants     int                        // Upper bound on retained grants before evicting the oldest.
	now           func() time.Time           // Clock source used for issuing and checking expiration.
	invalidations GrantInvalidationPublisher
}

// newGrantStore constructs an empty bounded grant store using the supplied clock.
func newGrantStore(now func() time.Time, invalidations GrantInvalidationPublisher) *grantStore {
	return &grantStore{
		mu:            sync.Mutex{},
		order:         list.List{},
		byToken:       make(map[string]*list.Element),
		byKey:         make(map[grantKey]*list.Element),
		maxGrants:     defaultMaxGrants,
		now:           now,
		invalidations: invalidations,
	}
}

// issue returns an existing live token with an extended deadline or allocates a new grant token.
func (s *grantStore) issue(key grantKey) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if el := s.byKey[key]; el != nil {
		g := el.Value.(*grant)
		if now.Before(g.expiresAt) {
			g.expiresAt = now.Add(defaultGrantTTL)
			s.order.MoveToFront(el)
			return g.token
		}
		s.remove(el)
	}
	var raw [tokenBytes]byte
	rand.Read(raw[:])
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	el := s.order.PushFront(&grant{
		key:       key,
		token:     token,
		expiresAt: now.Add(defaultGrantTTL),
	})
	s.byKey[key] = el
	s.byToken[token] = el
	if s.order.Len() > s.maxGrants {
		s.remove(s.order.Back())
	}
	return token
}

// lookup resolves a live token to its grantKey and refreshes recency without extending expiration.
func (s *grantStore) lookup(token string) (grantKey, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	el := s.findLocked(token)
	if el == nil {
		return grantKey{}, false
	}
	s.order.MoveToFront(el)
	return el.Value.(*grant).key, true
}

// findLocked checks token lifetime without affecting recency or expiration.
func (s *grantStore) findLocked(token string) *list.Element {
	el := s.byToken[token]
	if el != nil && !s.now().Before(el.Value.(*grant).expiresAt) {
		s.remove(el)
		return nil
	}
	return el
}

// snapshot returns the current grant without updating expiry or LRU position.
func (s *grantStore) snapshot(token string) (grant, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	el := s.findLocked(token)
	if el == nil {
		return grant{}, false
	}
	return *el.Value.(*grant), true
}

// revoke invalidates both indexes for all matching origins.
func (s *grantStore) revoke(matches func(grantKey) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, el := range s.byKey {
		if matches(key) {
			s.remove(el)
		}
	}
}

// remove deletes one grant element from the recency list and both lookup indexes.
func (s *grantStore) remove(el *list.Element) {
	g := s.order.Remove(el).(*grant)
	delete(s.byToken, g.token)
	delete(s.byKey, g.key)
	if s.invalidations != nil {
		s.invalidations.NotifyGrantInvalidated(g.token)
	}
}

// RevokeProject invalidates all grants issued for a permanently deleted project.
func (s *Service) RevokeProject(projectKey string) {
	s.grants.revoke(func(key grantKey) bool {
		return key.origin.Kind == web.FileOriginProject && key.origin.ID == projectKey
	})
}
