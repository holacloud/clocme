package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/holacloud/store"

	"github.com/holacloud/clocme/embeds"
	"github.com/holacloud/clocme/model"
	"github.com/holacloud/clocme/raster"
	"github.com/holacloud/clocme/service"
	"github.com/holacloud/clocme/telegram"
)

func TestClassifyEmbed(t *testing.T) {
	cases := []struct {
		name    string
		headers []string
		source  string
		key     string
		counted bool
	}{
		{"github camo", []string{"User-Agent", "github-camo (876de43e)"}, model.EmbedGitHub, "", true},
		{"other site", []string{"User-Agent", "Mozilla/5.0 Firefox/130", "Referer", "https://Blog.Example.org/post/1", "Sec-Fetch-Site", "cross-site"}, model.EmbedWeb, "blog.example.org", true},
		{"same site, other subdomain", []string{"Referer", "https://hola.cloud/", "Sec-Fetch-Site", "same-site"}, model.EmbedWeb, "hola.cloud", true},
		{"own page, fetch metadata", []string{"Referer", "https://cloc.example/", "Sec-Fetch-Site", "same-origin"}, "", "", false},
		{"own page, referer only", []string{"Referer", "https://cloc.example/github.com/a/b"}, "", "", false},
		{"own page, proxied host", []string{"Referer", "http://localhost:7070/"}, "", "", false},
		{"slack preview", []string{"User-Agent", "Slackbot-LinkExpanding 1.0 (+https://api.slack.com/robots)"}, model.EmbedPreview, "slackbot", true},
		{"google images", []string{"User-Agent", "Googlebot-Image/1.0"}, model.EmbedPreview, "googlebot-image", true},
		{"curl", []string{"User-Agent", "curl/8.5.0"}, model.EmbedOther, "curl", true},
		{"browser, no referer", []string{"User-Agent", "Mozilla/5.0 (X11; Linux x86_64) Firefox/130"}, model.EmbedOther, "browser", true},
		{"unknown bot", []string{"User-Agent", "Mozilla/5.0 (compatible; AhrefsBot/7.0; +http://ahrefs.com/robot/)"}, model.EmbedOther, "AhrefsBot", true},
		{"no user agent", nil, model.EmbedOther, "-", true},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/github.com/a/b.svg", nil)
		r.Host = "localhost:7070"
		for i := 0; i+1 < len(c.headers); i += 2 {
			r.Header.Set(c.headers[i], c.headers[i+1])
		}
		h, ok := classifyEmbed(r, "cloc.example", r.Host)
		if ok != c.counted || h.Source != c.source || h.Key != c.key {
			t.Errorf("%s: got %+v %v, want %s %q %v", c.name, h, ok, c.source, c.key, c.counted)
		}
	}
}

func newEmbedsAPI(t *testing.T, admins []string, repos ...*model.Repo) (*httptest.Server, *embeds.Counter) {
	t.Helper()
	rs := store.NewStoreMemory[model.Repo]()
	for _, r := range repos {
		rs.Put(context.Background(), r)
	}
	svc := service.New(rs, store.NewStoreMemory[model.Series](), store.NewStoreMemory[model.Owner](), nil, nil, telegram.New(telegram.Config{}), service.Options{RefreshInterval: time.Hour})
	counter, err := embeds.New(context.Background(), store.NewStoreMemory[model.Embeds]())
	if err != nil {
		t.Fatal(err)
	}
	b, err := New(svc, raster.New(), Options{BaseURL: "https://cloc.example", Version: "test", Embeds: counter, Admins: admins})
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(b)
	t.Cleanup(s.Close)
	return s, counter
}

func TestImageHitsAreCounted(t *testing.T) {
	s, counter := newEmbedsAPI(t, nil, testRepo("fulldump", "box", model.StatusReady, "abc"))

	get(t, s.URL+"/github.com/fulldump/box", "User-Agent", "github-camo (1234)")
	get(t, s.URL+"/github.com/fulldump/box.svg", "Referer", "https://blog.example/")
	get(t, s.URL+"/github.com/fulldump/box.svg", "Referer", "https://cloc.example/", "Sec-Fetch-Site", "same-origin") // home card
	get(t, s.URL+"/github.com/fulldump/box", "Accept", "text/html", "Sec-Fetch-Dest", "document")                  // the page itself
	get(t, s.URL+"/github.com/fulldump/box.json")
	get(t, s.URL+"/github.com/nobody/new.svg", "User-Agent", "github-camo (1234)") // new repos count too

	snap := counter.Snapshot()
	if len(snap) != 2 {
		t.Errorf("want 2 repos counted, got %d", len(snap))
	}
	var box *model.Embeds
	for _, e := range snap {
		if e.Slug == "github.com/fulldump/box" {
			box = e
		}
	}
	if box == nil {
		t.Fatalf("not counted: %+v", snap)
	}
	if box.Total != 2 || box.Sources[model.EmbedGitHub] != 1 || box.Referers["blog.example"] != 1 {
		t.Errorf("counters %+v", box)
	}
}

func TestAdminAuth(t *testing.T) {
	glue := func(id, nick, email string) []string {
		return []string{"X-Glue-Authentication", `{"session":{"id":"s"},"user":{"id":"` + id + `","nick":"` + nick + `","email":"` + email + `"}}`}
	}
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	do := func(t *testing.T, url string, headers ...string) (*http.Response, string) {
		req, _ := http.NewRequest("GET", url, nil)
		for i := 0; i+1 < len(headers); i += 2 {
			req.Header.Set(headers[i], headers[i+1])
		}
		resp, err := noRedirect.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}

	t.Run("disabled without admins", func(t *testing.T) {
		s, _ := newEmbedsAPI(t, nil)
		if resp, _ := do(t, s.URL+"/admin", glue("u1", "me", "me@example.com")...); resp.StatusCode != 404 {
			t.Errorf("status %d", resp.StatusCode)
		}
	})

	s, counter := newEmbedsAPI(t, []string{"Me@Example.com", "u2"}, testRepo("fulldump", "box", model.StatusReady, "abc"))
	counter.Count(testRepo("fulldump", "box", model.StatusReady, "abc"), embeds.Hit{Source: model.EmbedWeb, Key: "blog.example"})

	resp, _ := do(t, s.URL+"/admin")
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/auth/login?return_to=%2Fadmin" {
		t.Errorf("anonymous: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	if resp, _ := do(t, s.URL+"/admin", "X-Glue-Authentication", "not json"); resp.StatusCode != http.StatusFound {
		t.Errorf("bad header: %d", resp.StatusCode)
	}
	if resp, _ := do(t, s.URL+"/admin", glue("u9", "other", "other@example.com")...); resp.StatusCode != http.StatusForbidden {
		t.Errorf("not an admin: %d", resp.StatusCode)
	}

	for _, who := range [][]string{glue("u1", "me", "me@example.com"), glue("u2", "", "")} {
		resp, body := do(t, s.URL+"/admin", who...)
		if resp.StatusCode != 200 {
			t.Fatalf("admin: %d", resp.StatusCode)
		}
		for _, want := range []string{"github.com/fulldump/box", "blog.example", `<meta name="robots" content="noindex">`} {
			if !strings.Contains(body, want) {
				t.Errorf("admin page misses %q", want)
			}
		}
		if strings.Contains(body, "umami") {
			t.Error("admin page must not load analytics")
		}
		if resp.Header.Get("Cache-Control") != "no-store" {
			t.Error("admin page must not be cached")
		}
	}
}
