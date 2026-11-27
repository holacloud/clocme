package embeds

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/holacloud/store"

	"github.com/holacloud/clocme/model"
)

func repo(owner, name string) *model.Repo {
	id, _ := model.RepoID("github.com", owner, name)
	return &model.Repo{Id: store.NewId(id), Host: "github.com", Owner: owner, Name: name}
}

func TestCountFlushReload(t *testing.T) {
	ctx := context.Background()
	st := store.NewStoreMemory[model.Embeds]()
	c, err := New(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }

	box := repo("fulldump", "box")
	c.Count(box, Hit{Source: model.EmbedGitHub})
	c.Count(box, Hit{Source: model.EmbedGitHub})
	c.Count(box, Hit{Source: model.EmbedWeb, Key: "blog.example"})
	c.Count(box, Hit{Source: model.EmbedOther, Key: "curl"})
	c.Count(repo("a", "b"), Hit{Source: model.EmbedPreview, Key: "slackbot"})

	if err := c.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	// a second flush after more hits must not fail on the store versions
	c.Count(box, Hit{Source: model.EmbedGitHub})
	if err := c.Flush(ctx); err != nil {
		t.Fatal(err)
	}

	c2, err := New(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	snap := c2.Snapshot()
	if len(snap) != 2 || snap[0].Slug != "github.com/fulldump/box" {
		t.Fatalf("snapshot %+v", snap)
	}
	e := snap[0]
	if e.Total != 5 || e.Sources[model.EmbedGitHub] != 3 || e.Referers["blog.example"] != 1 || e.Clients["curl"] != 1 {
		t.Errorf("counters %+v", e)
	}
	if e.Days["2026-11-27"] != 5 || !e.FirstAt.Equal(now) || !e.LastAt.Equal(now) {
		t.Errorf("days/dates %+v", e)
	}
}

func TestLimitsAndPruning(t *testing.T) {
	c, _ := New(context.Background(), store.NewStoreMemory[model.Embeds]())
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }
	r := repo("o", "r")

	for i := 0; i < maxKeys+10; i++ {
		c.Count(r, Hit{Source: model.EmbedWeb, Key: fmt.Sprintf("site%d.example", i)})
	}
	e := c.Snapshot()[0]
	// the first maxKeys sites, plus "(others)" with the rest
	if len(e.Referers) != maxKeys+1 || e.Referers[OthersKey] != 10 {
		t.Errorf("referers: %d keys, others=%d", len(e.Referers), e.Referers[OthersKey])
	}

	now = now.AddDate(0, 0, keepDays+5)
	c.Count(r, Hit{Source: model.EmbedGitHub})
	e = c.Snapshot()[0]
	if len(e.Days) != 1 {
		t.Errorf("old days not pruned: %v", e.Days)
	}
}
