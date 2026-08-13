package genericmethods

import (
	"reflect"
	"sort"
	"strings"
	"testing"
)

// sampleArticles is the fixture every store test works from. It is a small but
// realistic slice: two authors, a mix of published and draft rows, and word
// counts that make the fold arithmetic checkable by hand.
func sampleArticles() []Article {
	return []Article{
		{ID: "a-01", Title: "Reading a Go escape analysis dump", Author: "priya", WordCount: 1420, Published: true, Tags: []string{"go", "performance"}},
		{ID: "a-02", Title: "Draft: sizing a connection pool", Author: "priya", WordCount: 310, Published: false, Tags: []string{"go", "databases"}},
		{ID: "a-03", Title: "What a TLS handshake actually sends", Author: "marcus", WordCount: 2050, Published: true, Tags: []string{"tls", "networking"}},
		{ID: "a-04", Title: "Draft: retry budgets", Author: "marcus", WordCount: 640, Published: false, Tags: []string{"reliability"}},
		{ID: "a-05", Title: "Cutting an allocation out of a hot loop", Author: "ines", WordCount: 980, Published: true, Tags: []string{"go", "performance"}},
	}
}

// newArticleStore builds a store keyed on Article.ID and loaded with the
// fixture, so each test starts from the same state.
func newArticleStore(t *testing.T) *Store[Article] {
	t.Helper()

	s := NewStore(func(a Article) string { return a.ID })
	for _, a := range sampleArticles() {
		if err := s.Add(a); err != nil {
			t.Fatalf("Add(%q): unexpected error: %v", a.ID, err)
		}
	}
	return s
}

func TestStoreAddAndGet(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		lookupID  string
		wantFound bool
		wantTitle string
	}{
		{
			name:      "existing published row",
			lookupID:  "a-01",
			wantFound: true,
			wantTitle: "Reading a Go escape analysis dump",
		},
		{
			name:      "existing draft row",
			lookupID:  "a-04",
			wantFound: true,
			wantTitle: "Draft: retry budgets",
		},
		{
			name:      "missing row",
			lookupID:  "a-99",
			wantFound: false,
		},
		{
			name:      "empty key",
			lookupID:  "",
			wantFound: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := newArticleStore(t)

			got, found := s.Get(tt.lookupID)
			if found != tt.wantFound {
				t.Fatalf("Get(%q) found = %v, want %v", tt.lookupID, found, tt.wantFound)
			}
			if !tt.wantFound {
				return
			}
			if got.Title != tt.wantTitle {
				t.Errorf("Get(%q).Title = %q, want %q", tt.lookupID, got.Title, tt.wantTitle)
			}
		})
	}
}

func TestStoreAddRejectsDuplicateKey(t *testing.T) {
	t.Parallel()

	s := newArticleStore(t)

	err := s.Add(Article{ID: "a-01", Title: "A different article with a taken ID"})
	if err == nil {
		t.Fatal("Add with a duplicate key returned nil error, want ErrDuplicateKey")
	}
	if !strings.Contains(err.Error(), "a-01") {
		t.Errorf("error %q does not mention the offending key %q", err, "a-01")
	}
	if got, want := s.Len(), len(sampleArticles()); got != want {
		t.Errorf("Len() after rejected Add = %d, want %d", got, want)
	}
}

// TestProjectMethodMatchesFunction is the central claim of this directory: the
// Go 1.27 generic method and the pre-1.27 package-level workaround compute the
// same answer. Every projection case runs through both forms and the results
// are compared, so the two implementations cannot drift apart silently.
func TestProjectMethodMatchesFunction(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		project func(Article) string
		want    []string
	}{
		{
			name:    "titles",
			project: func(a Article) string { return a.Title },
			want: []string{
				"Reading a Go escape analysis dump",
				"Draft: sizing a connection pool",
				"What a TLS handshake actually sends",
				"Draft: retry budgets",
				"Cutting an allocation out of a hot loop",
			},
		},
		{
			name:    "author slugs",
			project: func(a Article) string { return a.Author + "/" + a.ID },
			want: []string{
				"priya/a-01",
				"priya/a-02",
				"marcus/a-03",
				"marcus/a-04",
				"ines/a-05",
			},
		},
		{
			name: "primary tag with a fallback for untagged rows",
			project: func(a Article) string {
				if len(a.Tags) == 0 {
					return "untagged"
				}
				return a.Tags[0]
			},
			want: []string{"go", "go", "tls", "reliability", "go"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := newArticleStore(t)

			// Go 1.27 form: a generic method, type argument inferred from the
			// function literal's return type.
			viaMethod := s.Project(tt.project)

			// Pre-1.27 form: a package-level generic function that takes the
			// store as its first argument.
			viaFunction := ProjectStore(s, tt.project)

			if !reflect.DeepEqual(viaMethod, tt.want) {
				t.Errorf("s.Project(...) = %v, want %v", viaMethod, tt.want)
			}
			if !reflect.DeepEqual(viaFunction, tt.want) {
				t.Errorf("ProjectStore(s, ...) = %v, want %v", viaFunction, tt.want)
			}
			if !reflect.DeepEqual(viaMethod, viaFunction) {
				t.Errorf("method and function forms disagree:\n  method:   %v\n  function: %v", viaMethod, viaFunction)
			}
		})
	}
}

// TestProjectChangesElementType checks the property that made generic methods
// necessary in the first place: the result element type is chosen by the
// caller, not fixed by the receiver's type parameter.
func TestProjectChangesElementType(t *testing.T) {
	t.Parallel()

	s := newArticleStore(t)

	wordCounts := s.Project(func(a Article) int { return a.WordCount })
	wantCounts := []int{1420, 310, 2050, 640, 980}
	if !reflect.DeepEqual(wordCounts, wantCounts) {
		t.Errorf("Project to int = %v, want %v", wordCounts, wantCounts)
	}

	published := s.Project(func(a Article) bool { return a.Published })
	wantPublished := []bool{true, false, true, false, true}
	if !reflect.DeepEqual(published, wantPublished) {
		t.Errorf("Project to bool = %v, want %v", published, wantPublished)
	}

	// A struct result type, to show the projection is not limited to scalars.
	type summary struct {
		ID    string
		Words int
	}
	summaries := s.Project(func(a Article) summary { return summary{ID: a.ID, Words: a.WordCount} })
	if got, want := len(summaries), 5; got != want {
		t.Fatalf("len(summaries) = %d, want %d", got, want)
	}
	if summaries[2] != (summary{ID: "a-03", Words: 2050}) {
		t.Errorf("summaries[2] = %+v, want {a-03 2050}", summaries[2])
	}
}

func TestGroupByMethodMatchesFunction(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		key  func(Article) string
		want map[string][]string // group key -> sorted article IDs
	}{
		{
			name: "by author",
			key:  func(a Article) string { return a.Author },
			want: map[string][]string{
				"priya":  {"a-01", "a-02"},
				"marcus": {"a-03", "a-04"},
				"ines":   {"a-05"},
			},
		},
		{
			name: "by publication state",
			key: func(a Article) string {
				if a.Published {
					return "published"
				}
				return "draft"
			},
			want: map[string][]string{
				"published": {"a-01", "a-03", "a-05"},
				"draft":     {"a-02", "a-04"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := newArticleStore(t)

			viaMethod := idsByGroup(s.GroupBy(tt.key))
			viaFunction := idsByGroup(GroupStoreBy(s, tt.key))

			if !reflect.DeepEqual(viaMethod, tt.want) {
				t.Errorf("s.GroupBy(...) = %v, want %v", viaMethod, tt.want)
			}
			if !reflect.DeepEqual(viaFunction, tt.want) {
				t.Errorf("GroupStoreBy(s, ...) = %v, want %v", viaFunction, tt.want)
			}
		})
	}
}

// TestGroupByNonStringKey exercises a comparable-but-not-string group key, the
// case that forces the method's own type parameter to be independent of the
// receiver's.
func TestGroupByNonStringKey(t *testing.T) {
	t.Parallel()

	s := newArticleStore(t)

	// Bucket by rounded-down thousand-word band.
	groups := s.GroupBy(func(a Article) int { return a.WordCount / 1000 })

	if got, want := len(groups), 3; got != want {
		t.Fatalf("len(groups) = %d, want %d (bands 0, 1 and 2)", got, want)
	}
	if got, want := len(groups[0]), 3; got != want {
		t.Errorf("band 0 holds %d articles, want %d", got, want)
	}
	if got, want := len(groups[2]), 1; got != want {
		t.Errorf("band 2 holds %d articles, want %d", got, want)
	}
}

func TestFoldMethodMatchesFunction(t *testing.T) {
	t.Parallel()

	s := newArticleStore(t)

	t.Run("sum word counts into an int", func(t *testing.T) {
		step := func(total int, a Article) int { return total + a.WordCount }

		viaMethod := s.Fold(0, step)
		viaFunction := FoldStore(s, 0, step)

		const want = 1420 + 310 + 2050 + 640 + 980
		if viaMethod != want {
			t.Errorf("s.Fold = %d, want %d", viaMethod, want)
		}
		if viaFunction != want {
			t.Errorf("FoldStore = %d, want %d", viaFunction, want)
		}
	})

	t.Run("accumulate into a struct", func(t *testing.T) {
		type stats struct {
			Published int
			Drafts    int
			Words     int
		}
		step := func(acc stats, a Article) stats {
			acc.Words += a.WordCount
			if a.Published {
				acc.Published++
			} else {
				acc.Drafts++
			}
			return acc
		}

		want := stats{Published: 3, Drafts: 2, Words: 5400}

		if got := s.Fold(stats{}, step); got != want {
			t.Errorf("s.Fold = %+v, want %+v", got, want)
		}
		if got := FoldStore(s, stats{}, step); got != want {
			t.Errorf("FoldStore = %+v, want %+v", got, want)
		}
	})
}

// TestQueryChaining is the ergonomic argument for generic methods. The 1.27
// form reads left to right; the pre-1.27 form has to wrap the whole chain in a
// package-level call, so the reader meets the projection before the filter.
func TestQueryChaining(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		preds []func(Article) bool
		want  []string
	}{
		{
			name:  "no filters",
			preds: nil,
			want:  []string{"a-01", "a-02", "a-03", "a-04", "a-05"},
		},
		{
			name: "published only",
			preds: []func(Article) bool{
				func(a Article) bool { return a.Published },
			},
			want: []string{"a-01", "a-03", "a-05"},
		},
		{
			name: "published and long enough to matter",
			preds: []func(Article) bool{
				func(a Article) bool { return a.Published },
				func(a Article) bool { return a.WordCount >= 1000 },
			},
			want: []string{"a-01", "a-03"},
		},
		{
			name: "filters that exclude everything",
			preds: []func(Article) bool{
				func(a Article) bool { return a.WordCount > 10000 },
			},
			want: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := newArticleStore(t)

			// Go 1.27: the terminal projection is a method, so it chains.
			q := s.Query()
			for _, p := range tt.preds {
				q = q.Where(p)
			}
			viaMethod := q.Collect(func(a Article) string { return a.ID })

			// Pre-1.27: the terminal projection has to be a package-level
			// function wrapping the chain.
			q2 := s.Query()
			for _, p := range tt.preds {
				q2 = q2.Where(p)
			}
			viaFunction := CollectQuery(q2, func(a Article) string { return a.ID })

			if !reflect.DeepEqual(viaMethod, tt.want) {
				t.Errorf("q.Collect(...) = %v, want %v", viaMethod, tt.want)
			}
			if !reflect.DeepEqual(viaFunction, tt.want) {
				t.Errorf("CollectQuery(q, ...) = %v, want %v", viaFunction, tt.want)
			}
		})
	}
}

// TestGenericMethodsAreNotInTheRuntimeMethodSet records a deterministic,
// contention-immune fact about rc1: a generic method is not part of the type's
// runtime method set. reflect cannot see it, and no interface can require it.
//
// Store[Article] has three ordinary exported methods and three generic ones.
// reflect reports only the ordinary ones.
func TestGenericMethodsAreNotInTheRuntimeMethodSet(t *testing.T) {
	t.Parallel()

	rt := reflect.TypeOf(&Store[Article]{})

	var names []string
	for i := range rt.NumMethod() {
		names = append(names, rt.Method(i).Name)
	}
	sort.Strings(names)

	// Add, Get, Len, All and Query are ordinary methods. Project, GroupBy and
	// Fold are generic and must be absent.
	want := []string{"Add", "All", "Get", "Len", "Query"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("reflect method set of *Store[Article] = %v, want %v", names, want)
	}

	for _, absent := range []string{"Project", "GroupBy", "Fold"} {
		if _, ok := rt.MethodByName(absent); ok {
			t.Errorf("generic method %q unexpectedly present in the runtime method set", absent)
		}
	}
}

// TestGenericMethodValueAndExpression pins down the two ways a generic method
// can be turned into a value. Both need the type argument supplied, either
// explicitly or by an assignment context that determines it.
func TestGenericMethodValueAndExpression(t *testing.T) {
	t.Parallel()

	s := newArticleStore(t)

	// Method expression with an explicit type argument.
	projectExpr := (*Store[Article]).Project[string]
	gotExpr := projectExpr(s, func(a Article) string { return a.ID })

	// Method value with an explicit type argument.
	projectValue := s.Project[string]
	gotValue := projectValue(func(a Article) string { return a.ID })

	// Method value whose type argument is inferred from the assignment
	// context. This is generalised function type inference applied to a
	// generic method, and it needs go1.27.
	var projectInferred func(func(Article) string) []string = s.Project
	gotInferred := projectInferred(func(a Article) string { return a.ID })

	want := []string{"a-01", "a-02", "a-03", "a-04", "a-05"}
	for name, got := range map[string][]string{
		"method expression": gotExpr,
		"method value":      gotValue,
		"inferred value":    gotInferred,
	} {
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
}

// idsByGroup flattens a grouping into a map of group key to sorted article IDs
// so two groupings can be compared without depending on slice order.
func idsByGroup[K comparable](groups map[K][]Article) map[K][]string {
	out := make(map[K][]string, len(groups))
	for k, arts := range groups {
		ids := make([]string, 0, len(arts))
		for _, a := range arts {
			ids = append(ids, a.ID)
		}
		sort.Strings(ids)
		out[k] = ids
	}
	return out
}
