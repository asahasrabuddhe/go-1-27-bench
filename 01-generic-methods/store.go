package genericmethods

import "fmt"

// Article is one row in a small content platform's catalogue. It is the entity
// every example in this file stores, projects and groups.
type Article struct {
	ID        string
	Title     string
	Author    string
	WordCount int
	Published bool
	Tags      []string
}

// Store is an in-memory entity store generic over its element type. E is fixed
// when the store is created: a Store[Article] holds articles and nothing else.
//
// The interesting question is what happens when a caller wants a *different*
// type out of the store: a slice of titles, a map keyed on author, a single
// accumulated total. Before Go 1.27 the receiver's type parameter was the only
// one a method could use, so those operations could not be methods at all.
type Store[E any] struct {
	// keyOf extracts the primary key for an element. Supplying it at
	// construction keeps Store usable with entities that have no common
	// interface.
	keyOf func(E) string

	// items preserves insertion order, which every projection and query
	// result inherits. Callers of a store want stable output.
	items []E

	// index maps primary key to a position in items, so Get is O(1).
	index map[string]int
}

// NewStore returns an empty Store whose primary key is computed by keyOf.
func NewStore[E any](keyOf func(E) string) *Store[E] {
	return &Store[E]{
		keyOf: keyOf,
		index: make(map[string]int),
	}
}

// Add inserts e. It reports an error rather than overwriting when the key is
// already present, because a silent overwrite in a catalogue is a data loss
// bug that surfaces a long way from its cause.
func (s *Store[E]) Add(e E) error {
	key := s.keyOf(e)
	if _, exists := s.index[key]; exists {
		return fmt.Errorf("store: key %q already present", key)
	}
	s.index[key] = len(s.items)
	s.items = append(s.items, e)
	return nil
}

// Get returns the element with the given primary key.
func (s *Store[E]) Get(key string) (E, bool) {
	i, ok := s.index[key]
	if !ok {
		var zero E
		return zero, false
	}
	return s.items[i], true
}

// Len returns the number of stored elements.
func (s *Store[E]) Len() int { return len(s.items) }

// All returns a copy of the stored elements in insertion order. The copy stops
// a caller mutating the store's backing array by accident.
func (s *Store[E]) All() []E {
	out := make([]E, len(s.items))
	copy(out, s.items)
	return out
}

// ---------------------------------------------------------------------------
// Go 1.27 form: generic methods.
//
// Each of these declares a type parameter of its own, in addition to the E
// declared by the receiver. That is the language change: a method declaration
// may now carry a type parameter list [Go 1.27].
//
// Gated on the language version. Compiled by go1.27rc1 against a go.mod that
// says `go 1.26`, each one fails with:
//
//	generic method requires go1.27 or later (-lang was set to go1.26; check go.mod)
// ---------------------------------------------------------------------------

// Project applies f to every element in insertion order and returns the
// results. R is the method's own type parameter, inferred at the call site from
// f's return type, so one store can produce slices of any element type.
func (s *Store[E]) Project[R any](f func(E) R) []R {
	out := make([]R, len(s.items))
	for i, e := range s.items {
		out[i] = f(e)
	}
	return out
}

// GroupBy buckets the stored elements by the key f returns. K is constrained to
// comparable because it is used as a map key; E is not, which is why the two
// type parameters have to be declared separately.
func (s *Store[E]) GroupBy[K comparable](f func(E) K) map[K][]E {
	groups := make(map[K][]E)
	for _, e := range s.items {
		k := f(e)
		groups[k] = append(groups[k], e)
	}
	return groups
}

// Fold reduces the store to a single accumulated value, starting from init and
// applying step in insertion order.
func (s *Store[E]) Fold[A any](init A, step func(A, E) A) A {
	acc := init
	for _, e := range s.items {
		acc = step(acc, e)
	}
	return acc
}

// ---------------------------------------------------------------------------
// Pre-1.27 form: package-level generic functions taking the receiver as their
// first parameter.
//
// These compile under every Go version from 1.18 onwards and are what the
// standard library and most generic packages settled on. They are kept here
// deliberately: the tests run both forms over the same inputs and compare the
// results, so the comparison in the post is between two implementations that
// both actually run.
//
// The cost is at the call site, not in the body. A package-level function
// cannot be chained, so a pipeline reads inside out.
// ---------------------------------------------------------------------------

// ProjectStore is the pre-1.27 equivalent of (*Store[E]).Project.
func ProjectStore[E, R any](s *Store[E], f func(E) R) []R {
	out := make([]R, len(s.items))
	for i, e := range s.items {
		out[i] = f(e)
	}
	return out
}

// GroupStoreBy is the pre-1.27 equivalent of (*Store[E]).GroupBy.
func GroupStoreBy[E any, K comparable](s *Store[E], f func(E) K) map[K][]E {
	groups := make(map[K][]E)
	for _, e := range s.items {
		k := f(e)
		groups[k] = append(groups[k], e)
	}
	return groups
}

// FoldStore is the pre-1.27 equivalent of (*Store[E]).Fold.
func FoldStore[E, A any](s *Store[E], init A, step func(A, E) A) A {
	acc := init
	for _, e := range s.items {
		acc = step(acc, e)
	}
	return acc
}

// ---------------------------------------------------------------------------
// Query builder.
//
// This is where the difference between the two forms stops being cosmetic. A
// builder's whole point is that calls chain. Before 1.27 the terminal step of
// a chain could not change the element type without leaving the chain, so the
// projection had to wrap the filter:
//
//	CollectQuery(store.Query().Where(published), byID)   // pre-1.27
//	store.Query().Where(published).Collect(byID)         // Go 1.27
// ---------------------------------------------------------------------------

// Query is a lazily evaluated filter chain over a Store.
type Query[E any] struct {
	src   []E
	preds []func(E) bool
}

// Query starts a new filter chain over the store's contents.
func (s *Store[E]) Query() *Query[E] {
	return &Query[E]{src: s.items}
}

// Where appends a predicate. It returns the receiver so calls chain.
func (q *Query[E]) Where(pred func(E) bool) *Query[E] {
	q.preds = append(q.preds, pred)
	return q
}

// Rows evaluates the chain and returns the matching elements. This terminal
// step never changed the element type, so it has always been expressible as a
// method.
func (q *Query[E]) Rows() []E {
	// The result is non-nil even when nothing matches, so callers can range
	// over it and tests can compare against an empty slice literal.
	out := make([]E, 0, len(q.src))
	for _, e := range q.src {
		if q.matches(e) {
			out = append(out, e)
		}
	}
	return out
}

// Collect evaluates the chain and projects each surviving element through f.
// R is the method's own type parameter, which is what makes this a Go 1.27
// declaration rather than a 1.18 one.
func (q *Query[E]) Collect[R any](f func(E) R) []R {
	out := make([]R, 0, len(q.src))
	for _, e := range q.src {
		if q.matches(e) {
			out = append(out, f(e))
		}
	}
	return out
}

// CollectQuery is the pre-1.27 equivalent of (*Query[E]).Collect.
func CollectQuery[E, R any](q *Query[E], f func(E) R) []R {
	out := make([]R, 0, len(q.src))
	for _, e := range q.src {
		if q.matches(e) {
			out = append(out, f(e))
		}
	}
	return out
}

// matches reports whether e satisfies every predicate in the chain.
func (q *Query[E]) matches(e E) bool {
	for _, pred := range q.preds {
		if !pred(e) {
			return false
		}
	}
	return true
}
