package model

import (
	"time"

	"github.com/holacloud/store"
)

// Embed sources: who fetched a chart image (SVG or PNG) from outside our own
// pages. They count fetches, not views: GitHub's proxy and link preview
// crawlers cache the image and only come back when it expires.
const (
	EmbedGitHub  = "github"  // GitHub's image proxy (camo): READMEs, issues, comments...
	EmbedWeb     = "web"     // an <img> in another site (Referer of another host)
	EmbedPreview = "preview" // link preview and search crawlers
	EmbedOther   = "other"   // no Referer: other proxies, email clients, curl...
)

// EmbedSources in display order.
var EmbedSources = []string{EmbedGitHub, EmbedWeb, EmbedPreview, EmbedOther}

// Embeds are the image fetch counters of one repo (same id as the Repo).
type Embeds struct {
	*store.Id `json:",inline"`

	Slug  string `json:"slug"` // host/owner/name, display case
	Total int64  `json:"total"`

	Sources  map[string]int64 `json:"sources"`            // EmbedGitHub... -> hits
	Referers map[string]int64 `json:"referers,omitempty"` // web: host of the page -> hits
	Clients  map[string]int64 `json:"clients,omitempty"`  // preview/other: client name -> hits
	Days     map[string]int64 `json:"days,omitempty"`     // "2006-01-02" (UTC) -> hits, recent days only

	FirstAt time.Time `json:"first_at"`
	LastAt  time.Time `json:"last_at"`
}
