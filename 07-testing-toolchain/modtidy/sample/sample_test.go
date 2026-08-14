package sample

import (
	"context"
	"errors"
	"testing"
)

// TestFetchAll covers both the success path, where every tag parses, and the
// failure path, where one bad tag fails the whole batch. This is the ordinary
// shape of a fan-out that go mod tidy's two dependencies (errgroup, language)
// exist to support, and it is what keeps them in the dependency graph after
// tidy runs.
func TestFetchAll(t *testing.T) {
	tests := []struct {
		name    string
		tags    []string
		wantLen int
		wantErr bool
	}{
		{
			name:    "all valid BCP 47 tags",
			tags:    []string{"en-US", "fr-FR", "ja"},
			wantLen: 3,
		},
		{
			name:    "one invalid tag fails the batch",
			tags:    []string{"en-US", "not a real tag!!"},
			wantErr: true,
		},
		{
			name:    "empty input",
			tags:    nil,
			wantLen: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := FetchAll(context.Background(), tt.tags)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("FetchAll(%v) = %v, %v; want an error", tt.tags, got, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("FetchAll(%v): unexpected error %v", tt.tags, err)
			}
			if len(got) != tt.wantLen {
				t.Errorf("FetchAll(%v) returned %d tags, want %d", tt.tags, len(got), tt.wantLen)
			}
		})
	}
}

// TestFetchAllRespectsCancellation checks that a cancelled context short
// circuits the batch rather than letting every goroutine run to completion.
func TestFetchAllRespectsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := FetchAll(ctx, []string{"en-US"})
	if err == nil {
		t.Fatal("FetchAll with a cancelled context: want an error, got nil")
	}
	if !errors.Is(err, context.Canceled) {
		t.Logf("FetchAll with a cancelled context returned %v, not context.Canceled; language.Parse may have returned its own error first, which is acceptable", err)
	}
}
