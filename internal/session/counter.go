package session

import (
	"context"
	"strings"
	"sync"
	"time"

	"taskmux/internal/git"
)

// counter keeps the line counts of checkouts. Counting takes git a moment, so
// it happens in the background and the list shows the last result.
type counter struct {
	mu    sync.Mutex
	trees map[string]*counted
	slots chan struct{}
	Run   func(context.Context, *git.Checkout) (git.LineCount, error)
}

type counted struct {
	git.LineCount
	branch string
	busy   bool
	next   time.Time
}

func NewCounter() *counter {
	return &counter{trees: map[string]*counted{}, slots: make(chan struct{}, 4), Run: func(ctx context.Context, c *git.Checkout) (git.LineCount, error) { return c.Count(ctx) }}
}

func countKey(c *git.Checkout) string { return strings.ToLower(c.Root) }

// get is the last known count.
func (k *counter) get(c *git.Checkout) git.LineCount {
	k.mu.Lock()
	defer k.mu.Unlock()
	if t := k.trees[countKey(c)]; t != nil && t.branch == c.Branch {
		return t.LineCount
	}
	return git.LineCount{}
}

// Fill puts the last known counts in the rows.
func (k *counter) Fill(rows []*Session) {
	for _, s := range rows {
		if s.Tree != nil {
			s.Changes = k.get(s.Tree)
		}
	}
}

// Update counts again where the last count is old. The returned channel closes
// when these counts are done.
func (k *counter) Update(rows []*Session) <-chan struct{} {
	var wg sync.WaitGroup
	k.mu.Lock()
	for _, s := range rows {
		c := s.Tree
		if c == nil {
			continue
		}
		t := k.trees[countKey(c)]
		if t == nil {
			t = &counted{}
			k.trees[countKey(c)] = t
		}
		if t.busy || t.branch == c.Branch && time.Now().Before(t.next) {
			continue
		}
		t.busy = true
		wg.Go(func() {
			k.slots <- struct{}{}
			defer func() { <-k.slots }()
			ctx, cancel := context.WithTimeout(context.Background(), countMost)
			defer cancel()
			start := time.Now()
			n, err := k.Run(ctx, c)
			took := time.Since(start)
			k.mu.Lock()
			defer k.mu.Unlock()
			if err != nil {
				n = git.LineCount{}
			}
			// A large repo is counted less often, to leave the disk alone.
			t.LineCount, t.branch, t.busy, t.next = n, c.Branch, false, time.Now().Add(max(countEvery, 20*took))
		})
	}
	k.mu.Unlock()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	return done
}

const (
	countEvery = 10 * time.Second
	countMost  = 20 * time.Second // a repo that takes longer shows no count
)

var Counts = NewCounter()
