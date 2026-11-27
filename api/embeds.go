package api

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/holacloud/clocme/embeds"
	"github.com/holacloud/clocme/model"
)

// classifyEmbed tells who fetched a chart image. ok is false for our own
// pages (home cards, repo page preview), which are not embeds.
func classifyEmbed(r *http.Request, ownHosts ...string) (h embeds.Hit, ok bool) {
	if r.Header.Get("Sec-Fetch-Site") == "same-origin" {
		return h, false
	}
	ua := r.Header.Get("User-Agent")
	lua := strings.ToLower(ua)

	refHost := ""
	if u, err := url.Parse(r.Referer()); err == nil {
		refHost = strings.ToLower(u.Hostname())
	}
	if refHost != "" {
		for _, own := range ownHosts {
			if own != "" && strings.EqualFold(refHost, stripPort(own)) {
				return h, false
			}
		}
	}

	switch {
	case strings.Contains(lua, "github-camo"):
		return embeds.Hit{Source: model.EmbedGitHub}, true
	case refHost != "":
		return embeds.Hit{Source: model.EmbedWeb, Key: refHost}, true
	}
	if bot := pageBotName(ua); bot != "" {
		return embeds.Hit{Source: model.EmbedPreview, Key: bot}, true
	}
	return embeds.Hit{Source: model.EmbedOther, Key: clientName(ua)}, true
}

func stripPort(host string) string {
	if h, _, ok := strings.Cut(host, ":"); ok {
		return h
	}
	return host
}

// pageBotName returns the matching pageBots entry (or googlebot-image).
func pageBotName(ua string) string {
	ua = strings.ToLower(ua)
	if strings.Contains(ua, "googlebot-image") {
		return "googlebot-image"
	}
	for _, b := range pageBots {
		if strings.Contains(ua, b) {
			return b
		}
	}
	return ""
}

// clientName is a short, low cardinality name for a User-Agent: the first
// product token ("curl/8.5" -> "curl"), "browser" for regular browsers
// (no Referer: opened directly or a no-referrer policy), "bot" for other
// crawlers, "-" when empty.
func clientName(ua string) string {
	ua = strings.TrimSpace(ua)
	if ua == "" {
		return "-"
	}
	lua := strings.ToLower(ua)
	if strings.HasPrefix(lua, "mozilla/") {
		if strings.Contains(lua, "bot") || strings.Contains(lua, "crawler") || strings.Contains(lua, "spider") {
			// "Mozilla/5.0 (compatible; SomeBot/1.0; +https://...)"
			if _, rest, ok := strings.Cut(ua, "compatible; "); ok {
				if name, _, _ := strings.Cut(rest, "/"); name != "" && len(name) <= 40 {
					return name
				}
			}
			return "bot"
		}
		return "browser"
	}
	name, _, _ := strings.Cut(ua, "/")
	name, _, _ = strings.Cut(name, " ")
	if len(name) > 40 {
		name = name[:40]
	}
	return name
}
