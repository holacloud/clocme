// Package embeds counts the chart images fetched from outside our own pages
// (READMEs through GitHub's proxy, other sites, link previews...), to know
// where the charts are embedded. Hits are counted in memory and persisted
// periodically, so an image request never waits for the disk.
package embeds

import (
	"context"
	"log/slog"
	"maps"
	"sort"
	"sync"
	"time"

	"github.com/holacloud/store"

	"github.com/holacloud/clocme/model"
)

const (
	// maxKeys bounds the referer and client maps of a repo; once full, new
	// keys are counted under OthersKey.
	maxKeys = 100
	// OthersKey collects the referers/clients beyond maxKeys.
	OthersKey = "(others)"
	// keepDays is how many days of daily totals are kept per repo.
	keepDays = 60
)

const dayFormat = "2006-01-02"

// Hit is one image fetch.
type Hit struct {
	Source string // model.EmbedGitHub...
	Key    string // referer host (web) or client name (preview, other); may be empty
}

type Counter struct {
	store store.Storer[model.Embeds]
	now   func() time.Time

	mu    sync.Mutex
	docs  map[string]*model.Embeds
	dirty map[string]bool
}

// New loads the stored counters.
func New(ctx context.Context, st store.Storer[model.Embeds]) (*Counter, error) {
	all, err := st.List(ctx)
	if err != nil {
		return nil, err
	}
	c := &Counter{
		store: st,
		now:   time.Now,
		docs:  make(map[string]*model.Embeds, len(all)),
		dirty: map[string]bool{},
	}
	for _, d := range all {
		c.docs[d.Id.Id] = d
	}
	return c, nil
}

// Count records a hit on a repo.
func (c *Counter) Count(repo *model.Repo, h Hit) {
	now := c.now().UTC()
	id := repo.Id.Id

	c.mu.Lock()
	defer c.mu.Unlock()

	d := c.docs[id]
	if d == nil {
		d = &model.Embeds{Id: store.NewId(id), FirstAt: now}
		c.docs[id] = d
	}
	d.Slug = repo.Slug() // display case may change
	d.Total++
	d.LastAt = now
	d.Sources = inc(d.Sources, h.Source, 0)
	if h.Key != "" {
		if h.Source == model.EmbedWeb {
			d.Referers = inc(d.Referers, h.Key, maxKeys)
		} else {
			d.Clients = inc(d.Clients, h.Key, maxKeys)
		}
	}
	day := now.Format(dayFormat)
	if _, ok := d.Days[day]; !ok {
		pruneDays(d.Days, now)
	}
	d.Days = inc(d.Days, day, 0)
	c.dirty[id] = true
}

// inc increments m[key], creating the map if needed. With limit > 0, a new
// key beyond limit entries is counted under OthersKey instead.
func inc(m map[string]int64, key string, limit int) map[string]int64 {
	if m == nil {
		m = map[string]int64{}
	}
	if _, ok := m[key]; !ok && limit > 0 && len(m) >= limit {
		key = OthersKey
	}
	m[key]++
	return m
}

func pruneDays(days map[string]int64, now time.Time) {
	oldest := now.AddDate(0, 0, -keepDays).Format(dayFormat)
	for k := range days {
		if k < oldest {
			delete(days, k)
		}
	}
}

// Snapshot returns a copy of every counter, most hit first.
func (c *Counter) Snapshot() []*model.Embeds {
	c.mu.Lock()
	out := make([]*model.Embeds, 0, len(c.docs))
	for _, d := range c.docs {
		out = append(out, clone(d))
	}
	c.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Total != out[j].Total {
			return out[i].Total > out[j].Total
		}
		return out[i].Slug < out[j].Slug
	})
	return out
}

func clone(d *model.Embeds) *model.Embeds {
	cp := *d
	cp.Id = store.NewId(d.Id.Id)
	cp.Id.SetVersion(d.Id.GetVersion())
	cp.Sources = maps.Clone(d.Sources)
	cp.Referers = maps.Clone(d.Referers)
	cp.Clients = maps.Clone(d.Clients)
	cp.Days = maps.Clone(d.Days)
	return &cp
}

// Flush persists the counters changed since the last flush.
func (c *Counter) Flush(ctx context.Context) error {
	c.mu.Lock()
	pending := make([]*model.Embeds, 0, len(c.dirty))
	for id := range c.dirty {
		pending = append(pending, clone(c.docs[id]))
	}
	c.dirty = map[string]bool{}
	c.mu.Unlock()

	var firstErr error
	for _, d := range pending {
		if err := c.store.Put(ctx, d); err != nil {
			slog.Error("save embed counters", "repo", d.Id.Id, "err", err)
			c.mu.Lock()
			c.dirty[d.Id.Id] = true // retry on the next flush
			c.mu.Unlock()
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		c.mu.Lock()
		// keep the version in sync, the store may check it on the next Put
		c.docs[d.Id.Id].Id.SetVersion(d.Id.GetVersion())
		c.mu.Unlock()
	}
	return firstErr
}

// Run flushes every interval until ctx is done, then flushes one last time.
func (c *Counter) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			c.Flush(ctx)
		case <-ctx.Done():
			final, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			c.Flush(final)
			cancel()
			return
		}
	}
}
