package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/holacloud/clocme/model"
)

// countEmbed records an image fetch that does not come from our own pages.
func (a *API) countEmbed(r *http.Request, repo *model.Repo) {
	if a.embeds == nil {
		return
	}
	own := ""
	if u, err := url.Parse(a.baseURL); err == nil {
		own = u.Host
	}
	if h, ok := classifyEmbed(r, own, r.Host, r.Header.Get("X-Forwarded-Host")); ok {
		a.embeds.Count(repo, h)
	}
}

// glueUser is the user that Glue2 (the proxy in front) authenticated, from
// the X-Glue-Authentication header. Glue2 always drops that header from the
// client request and sets it itself when there is a valid session, and the
// service only listens on loopback, so the header can be trusted. This
// requires "Auth" enabled in the Glue2 project; public pages keep working
// without a session.
type glueUser struct {
	ID    string `json:"id"`
	Nick  string `json:"nick"`
	Email string `json:"email"`
}

const xGlueAuthentication = "X-Glue-Authentication"

func glueAuth(r *http.Request) (glueUser, bool) {
	values := r.Header.Values(xGlueAuthentication)
	if len(values) != 1 || values[0] == "" || len(values[0]) > 8192 {
		return glueUser{}, false
	}
	var auth struct {
		User glueUser `json:"user"`
	}
	if err := json.Unmarshal([]byte(values[0]), &auth); err != nil || strings.TrimSpace(auth.User.ID) == "" {
		return glueUser{}, false
	}
	return auth.User, true
}

func (a *API) isAdmin(u glueUser) bool {
	for _, adm := range a.admins {
		adm = strings.TrimSpace(adm)
		if adm == "" {
			continue
		}
		if adm == u.ID || (u.Nick != "" && strings.EqualFold(adm, u.Nick)) || (u.Email != "" && strings.EqualFold(adm, u.Email)) {
			return true
		}
	}
	return false
}

// embedSourceLabels: display name and description of each embed source.
var embedSourceLabels = map[string][2]string{
	model.EmbedGitHub:  {"GitHub", "GitHub's image proxy: READMEs, issues, comments"},
	model.EmbedWeb:     {"Other sites", "<img> in pages of other sites"},
	model.EmbedPreview: {"Previews & crawlers", "Link previews (social networks, chats) and search crawlers"},
	model.EmbedOther:   {"Other", "No Referer: other image proxies, email clients, curl, direct opens"},
}

type countRow struct {
	Name  string
	Count int64
}

type dayBar struct {
	Day     string // 2006-01-02
	Count   int64
	Percent float64 // of the busiest day
}

type adminRepo struct {
	*model.Embeds
	Last7d   int64
	TopSites []countRow
}

type adminData struct {
	Meta    pageMeta
	User    glueUser
	Enabled bool // counting is configured

	Total   int64
	Today   int64
	Last7d  int64
	Last30d int64
	Sources []countRow // model.EmbedSources order
	Days    []dayBar   // last 30 days, oldest first

	Repos     []adminRepo
	MoreRepos int
	Referers  []countRow
	Clients   []countRow
}

const adminMaxRepos = 500

func (a *API) admin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex")
	if len(a.admins) == 0 {
		http.NotFound(w, r)
		return
	}
	user, ok := glueAuth(r)
	if !ok {
		// Glue2 login page, it comes back here after signing in
		http.Redirect(w, r, "/auth/login?return_to="+url.QueryEscape("/admin"), http.StatusFound)
		return
	}
	if !a.isAdmin(user) {
		slog.Warn("admin forbidden", "user_id", user.ID, "nick", user.Nick)
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	d := adminData{
		Meta:    pageMeta{Title: "Admin · cloc.hola.cloud", NoIndex: true, Private: true},
		User:    user,
		Enabled: a.embeds != nil,
	}
	if a.embeds != nil {
		fillAdmin(&d, a.embeds.Snapshot(), time.Now().UTC())
	}
	a.render(w, http.StatusOK, "admin.html", d)
}

// fillAdmin aggregates the per repo counters (sorted by total) for the page.
func fillAdmin(d *adminData, all []*model.Embeds, now time.Time) {
	const days = 30
	dayKeys := make([]string, days) // oldest first
	for i := range dayKeys {
		dayKeys[i] = now.AddDate(0, 0, i-days+1).Format("2006-01-02")
	}
	week := map[string]bool{}
	for _, k := range dayKeys[days-7:] {
		week[k] = true
	}

	sources := map[string]int64{}
	referers := map[string]int64{}
	clients := map[string]int64{}
	perDay := map[string]int64{}

	for i, e := range all {
		d.Total += e.Total
		for k, v := range e.Sources {
			sources[k] += v
		}
		for k, v := range e.Referers {
			referers[k] += v
		}
		for k, v := range e.Clients {
			clients[k] += v
		}
		var last7 int64
		for k, v := range e.Days {
			perDay[k] += v
			if week[k] {
				last7 += v
			}
		}
		if i < adminMaxRepos {
			d.Repos = append(d.Repos, adminRepo{Embeds: e, Last7d: last7, TopSites: top(e.Referers, 3)})
		}
	}
	d.MoreRepos = max(0, len(all)-adminMaxRepos)

	var busiest int64
	for _, k := range dayKeys {
		busiest = max(busiest, perDay[k])
	}
	for i, k := range dayKeys {
		n := perDay[k]
		d.Last30d += n
		if i >= days-7 {
			d.Last7d += n
		}
		bar := dayBar{Day: k, Count: n}
		if busiest > 0 {
			bar.Percent = 100 * float64(n) / float64(busiest)
		}
		d.Days = append(d.Days, bar)
	}
	d.Today = perDay[dayKeys[days-1]]

	for _, s := range model.EmbedSources {
		d.Sources = append(d.Sources, countRow{Name: s, Count: sources[s]})
	}
	d.Referers = top(referers, 50)
	d.Clients = top(clients, 50)
}

// top returns the n biggest entries of m, biggest first.
func top(m map[string]int64, n int) []countRow {
	rows := make([]countRow, 0, len(m))
	for k, v := range m {
		rows = append(rows, countRow{Name: k, Count: v})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Count != rows[j].Count {
			return rows[i].Count > rows[j].Count
		}
		return rows[i].Name < rows[j].Name
	})
	if len(rows) > n {
		rows = rows[:n]
	}
	return rows
}
