package webfile

import (
	"container/list"
	"crypto/rand"
	"encoding/base64"
	"sync"
	"time"

	"github.com/n-r-w/subfleet/internal/controller/web"
)

const (
	defaultMaxGrants = 10_000
	defaultGrantTTL  = 24 * time.Hour
	tokenBytes       = 16
)

type grantKey struct {
	origin web.FileOrigin
	path   string
}

type grant struct {
	key       grantKey
	token     string
	expiresAt time.Time
}

// Both indexes and the recency list change under a single lock.
// Only transcript projection can extend a grant's lifetime.
type grantStore struct {
	mu        sync.Mutex
	order     list.List
	byToken   map[string]*list.Element
	byKey     map[grantKey]*list.Element
	maxGrants int
	now       func() time.Time
}

func newGrantStore(now func() time.Time) *grantStore {
	return &grantStore{
		mu:        sync.Mutex{},
		order:     list.List{},
		byToken:   make(map[string]*list.Element),
		byKey:     make(map[grantKey]*list.Element),
		maxGrants: defaultMaxGrants,
		now:       now,
	}
}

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

func (s *grantStore) lookup(token string) (grantKey, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	el := s.byToken[token]
	if el == nil {
		return grantKey{}, false
	}
	g := el.Value.(*grant)
	if !s.now().Before(g.expiresAt) {
		s.remove(el)
		return grantKey{}, false
	}
	s.order.MoveToFront(el)
	return g.key, true
}

func (s *grantStore) remove(el *list.Element) {
	g := s.order.Remove(el).(*grant)
	delete(s.byToken, g.token)
	delete(s.byKey, g.key)
}
