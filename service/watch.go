// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gen2brain/beeep"

	newspaper "github.com/rangertaha/gnews"
	"github.com/rangertaha/gnews/internal/iptc"
	"github.com/rangertaha/gnews/store"
)

// Watch is what a user wants followed: keywords, a regular expression,
// IPTC Media Topics and named entities. Saved articles that match are
// recorded and notified, and it steers crawling: links whose titles or
// paths match are fetched first, the link model learns from its matches,
// and the sites with matches rank first. Watches come from the
// configuration file or from clients (AddWatch), kept in the database.
type Watch struct {
	Name string `yaml:"name"`
	// Keywords match as whole words or phrases, in any case: "heat pump"
	// matches "Heat-pump" and "heat  pump", not "heat pumps"; list both.
	Keywords []string `yaml:"keywords"`
	// Regex is a Go (RE2) regular expression, e.g. "(?i)heat[- ]pumps?".
	Regex string `yaml:"regex"`
	// Topics are IPTC Media Topics, by code ("20000763", "medtop:20000763")
	// or label ("election"); each matches its label and every narrower
	// topic's ("presidential election", "local election", …).
	Topics []string `yaml:"topics"`
	// Entities are named entities, "Name" or "TYPE:Name" with TYPE one of
	// PERSON, ORG, LOCATION, EVENT, MISC: an article matches when its entities
	// include one, or its title names it.
	Entities []string `yaml:"entities"`
	// In lists the parts searched: title, summary, keywords, text (default
	// all of them).
	In []string `yaml:"in"`
	// Sites limits it to articles from these domains.
	Sites []string `yaml:"sites"`
	// Notify sends a notification for its matches (default true).
	Notify *bool `yaml:"notify"`

	// Origin is "config" for a watch in the configuration file, "client"
	// for one a client added.
	Origin string `yaml:"-"`

	res      []*regexp.Regexp
	entities []watchEntity
}

// watchEntity is one of a watch's named entities.
type watchEntity struct {
	typ, name string // typ is "" for any type
}

// Notify configures the notifications of watch matches.
type Notify struct {
	// Enabled sends notifications at all (default true). false turns every
	// one off, whatever the watches say: matches are still recorded and
	// listed.
	Enabled *bool `yaml:"enabled"`
	// Desktop sends desktop notifications (default: when a desktop session
	// can be reached: D-Bus or a display on Linux, always on macOS and
	// Windows).
	Desktop *bool `yaml:"desktop"`
	// Command is run for each notification, without a shell, with
	// GNEWS_WATCH, GNEWS_TITLE, GNEWS_BODY, GNEWS_URL and GNEWS_COUNT in its
	// environment (also under their names before 1.0, NEWSPAPER_*), e.g.
	// [curl, -d, "$GNEWS_BODY",
	// ntfy.sh/mytopic] run through sh -c.
	Command []string `yaml:"command"`
	// MaxPerHour caps the notifications sent in an hour (default 30); the
	// matches past it are still recorded.
	MaxPerHour int `yaml:"max_per_hour"`
}

var watchFields = []string{"title", "summary", "keywords", "text"}

// compile checks w and builds its expressions.
func (w *Watch) compile() error {
	if !jobNameRe.MatchString(w.Name) {
		return fmt.Errorf("name %q: use letters, digits, '.', '_' and '-'", w.Name)
	}
	if len(w.Keywords) == 0 && w.Regex == "" && len(w.Topics) == 0 && len(w.Entities) == 0 {
		return errors.New("set keywords, regex, topics or entities")
	}
	w.res, w.entities = nil, nil
	terms := slices.Clone(w.Keywords)
	for i, tp := range w.Topics {
		t, ok := iptc.Find(tp)
		if !ok {
			return fmt.Errorf("topics: %q is not an IPTC Media Topic code or label", tp)
		}
		w.Topics[i] = t.Code
		for _, n := range iptc.Narrower(t.Code) {
			for _, l := range n.Label {
				terms = append(terms, l)
			}
		}
	}
	for _, e := range w.Entities {
		typ, name, ok := strings.Cut(e, ":")
		if !ok || !slices.Contains(entityTypes, strings.ToUpper(strings.TrimSpace(typ))) {
			typ, name = "", e
		}
		name = strings.Join(strings.Fields(name), " ")
		if name == "" {
			return errors.New("entities: an empty name")
		}
		w.entities = append(w.entities, watchEntity{strings.ToUpper(strings.TrimSpace(typ)), name})
		terms = append(terms, name)
	}
	slices.Sort(terms)
	terms = slices.Compact(terms)
	var alts []string
	for _, k := range terms {
		words := strings.Fields(k)
		if len(words) == 0 {
			return errors.New("an empty keyword")
		}
		for i, wd := range words {
			words[i] = regexp.QuoteMeta(wd)
		}
		alts = append(alts, strings.Join(words, `[\s\-_]+`))
	}
	if len(alts) > 0 {
		// RE2's \b is ASCII-only: spell out a Unicode word boundary.
		re, err := regexp.Compile(`(?i)(?:^|[^\pL\pN])(` + strings.Join(alts, "|") + `)(?:$|[^\pL\pN])`)
		if err != nil {
			return err
		}
		w.res = append(w.res, re)
	}
	if w.Regex != "" {
		re, err := regexp.Compile(w.Regex)
		if err != nil {
			return fmt.Errorf("regex: %w", err)
		}
		w.res = append(w.res, re)
	}
	if len(w.In) == 0 {
		w.In = watchFields
	}
	for _, f := range w.In {
		if !slices.Contains(watchFields, f) {
			return fmt.Errorf("in: %q is not one of %s", f, strings.Join(watchFields, ", "))
		}
	}
	for i, s := range w.Sites {
		d, err := store.SiteDomain(s)
		if err != nil {
			return fmt.Errorf("sites: %q is not a domain", s)
		}
		w.Sites[i] = d
	}
	if w.Notify == nil {
		t := true
		w.Notify = &t
	}
	return nil
}

// entityTypes are the types a watch's entity may name.
var entityTypes = []string{"PERSON", "ORG", "LOCATION", "EVENT", "MISC"}

// match reports whether w matches the article, with the matching text in
// context.
func (w *Watch) match(a *newspaper.Article) (string, bool) {
	if len(w.Sites) > 0 {
		d, err := store.SiteDomain(a.URL)
		if err != nil || !slices.ContainsFunc(w.Sites, func(s string) bool { return d == s || strings.HasSuffix(d, "."+s) }) {
			return "", false
		}
	}
	for _, we := range w.entities {
		for _, e := range a.Entities {
			if strings.EqualFold(e.Text, we.name) && (we.typ == "" || strings.EqualFold(e.Type, we.typ)) {
				return e.Type + ": " + e.Text, true
			}
		}
	}
	for _, f := range w.In {
		var text string
		switch f {
		case "title":
			text = a.Title
		case "summary":
			text = a.Summary
		case "keywords":
			text = strings.Join(a.Keywords, ", ")
		case "text":
			text = a.Text
		}
		for _, re := range w.res {
			if loc := re.FindStringSubmatchIndex(text); loc != nil {
				start, end := loc[0], loc[1]
				if len(loc) >= 4 && loc[2] >= 0 { // the keyword itself, without the boundaries
					start, end = loc[2], loc[3]
				}
				return snippet(text, start, end), true
			}
		}
	}
	return "", false
}

// matchURL reports whether w's terms appear in a link's path, as words:
// such links are fetched first.
func (w *Watch) matchURL(rawURL string) bool {
	_, path, ok := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(rawURL, "https://"), "http://"), "/")
	if !ok {
		return false
	}
	path = strings.NewReplacer("-", " ", "_", " ", "/", " ", ".", " ", "+", " ").Replace(path)
	for _, re := range w.res {
		if re.MatchString(path) {
			return true
		}
	}
	return false
}

// snippet is the text around [start, end), about 160 characters, cut at
// spaces.
func snippet(text string, start, end int) string {
	const around = 70
	lo, hi := max(start-around, 0), min(end+around, len(text))
	for lo > 0 && !utf8.RuneStart(text[lo]) {
		lo--
	}
	for hi < len(text) && !utf8.RuneStart(text[hi]) {
		hi++
	}
	s := text[lo:hi]
	if lo > 0 {
		if i := strings.IndexByte(s, ' '); i >= 0 && i < around/2 {
			s = s[i+1:]
		}
		s = "…" + s
	}
	if hi < len(text) {
		if i := strings.LastIndexByte(s, ' '); i > len(s)-around/2 {
			s = s[:i]
		}
		s += "…"
	}
	return strings.Join(strings.Fields(s), " ")
}

// watchURL reports whether any watch's terms are in a link: crawls fetch
// those first.
func (s *Service) watchURL(rawURL string) bool {
	ws := s.watchList()
	for i := range ws {
		if ws[i].matchURL(rawURL) {
			return true
		}
	}
	return false
}

// watchListed reports whether any watch's terms are in the title a link
// was listed under (its feed item's, news sitemap's, or link text), before
// it is downloaded: crawls fetch those first too.
func (s *Service) watchListed(title string) bool {
	if title == "" {
		return false
	}
	ws := s.watchList()
	for i := range ws {
		for _, re := range ws[i].res {
			if re.MatchString(title) {
				return true
			}
		}
	}
	return false
}

// matchSaved puts a saved article in its story, checks it against the
// watches, records the new matches, credits its news source, and queues a
// notification for each watch the story had not matched before.
func (s *Service) matchSaved(a *newspaper.Article, saved *store.Article) bool {
	if saved == nil {
		return false
	}
	found := s.watchMatches(a)
	s.recordSaved(a, saved, found)
	return len(found) > 0
}

// watchMatches checks an article against the watches: no database work,
// so a download does not wait on it.
func (s *Service) watchMatches(a *newspaper.Article) []store.Match {
	ws := s.watchList()
	var found []store.Match
	for i := range ws {
		w := &ws[i]
		if snip, ok := w.match(a); ok {
			found = append(found, store.Match{Watch: w.Name, Snippet: snip})
		}
	}
	return found
}

// recordSaved puts a saved article in its story and records its watch
// matches: the database half of matchSaved, which crawls run in the
// background (see postSave) so their downloads do not wait on it.
func (s *Service) recordSaved(a *newspaper.Article, saved *store.Article, found []store.Match) {
	var storyID uint
	if st, err := s.store.AssignStory(saved, s.now()); err != nil {
		s.log.Error("cannot assign story", "url", a.URL, "err", err)
	} else {
		storyID = st.ID
	}
	if len(found) == 0 {
		return
	}
	added, notify, err := s.store.RecordMatches(saved, storyID, found, s.now())
	if err != nil {
		s.log.Error("cannot record watch matches", "url", a.URL, "err", err)
		return
	}
	if storyID != 0 {
		if err := s.store.RefreshStory(storyID, s.now()); err != nil {
			s.log.Error("cannot update story", "story", storyID, "err", err)
		}
	}
	if len(added) == 0 {
		return
	}
	for _, m := range added {
		s.metrics.matches.WithLabelValues(m.Watch).Inc()
		s.log.Info("watch matched", "watch", m.Watch, "url", m.URL, "title", m.Title)
	}
	if d, err := store.SiteDomain(a.URL); err == nil {
		src, err := s.store.CreditSource(d, *s.conf().Sources.ActivateAfter > 0, s.now())
		if err != nil {
			s.log.Error("cannot credit source", "source", d, "err", err)
		} else if src != nil && src.Schedule != "" {
			if err := s.syncSourceJobs(); err != nil {
				s.log.Error("cannot schedule source", "source", d, "err", err)
			}
		}
	}
	s.noteMu.Lock()
	for _, m := range notify {
		if w := s.watch(m.Watch); w != nil && *w.Notify && *s.conf().Notify.Enabled {
			s.notes = append(s.notes, m)
		}
	}
	s.noteMu.Unlock()
}

func (s *Service) watch(name string) *Watch {
	ws := s.watchList()
	for i := range ws {
		if ws[i].Name == name {
			return &ws[i]
		}
	}
	return nil
}

// Notification is one notice of a watch's new matches.
type Notification struct {
	Watch string
	Title string
	Body  string
	URL   string // the first match's
	Count int
}

// flushNotes sends the queued matches, one notification per watch.
func (s *Service) flushNotes() {
	s.noteMu.Lock()
	notes := s.notes
	s.notes = nil
	s.noteMu.Unlock()
	if len(notes) == 0 {
		return
	}
	byWatch := map[string][]store.WatchMatch{}
	for _, m := range notes {
		byWatch[m.Watch] = append(byWatch[m.Watch], m)
	}
	names := make([]string, 0, len(byWatch))
	for n := range byWatch {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		ms := byWatch[name]
		n := Notification{Watch: name, URL: ms[0].URL, Count: len(ms)}
		if len(ms) == 1 {
			n.Title = "newspaper: " + name
			n.Body = ms[0].Title + " (" + ms[0].Site + ")"
		} else {
			n.Title = fmt.Sprintf("newspaper: %s, %d new stories", name, len(ms))
			var lines []string
			for i, m := range ms {
				if i == 3 {
					lines = append(lines, fmt.Sprintf("and %d more", len(ms)-3))
					break
				}
				lines = append(lines, "• "+m.Title+" ("+m.Site+")")
			}
			n.Body = strings.Join(lines, "\n")
		}
		if !s.allowNote() {
			s.metrics.notifications.WithLabelValues("all", "capped").Inc()
			continue
		}
		s.notify(n)
	}
}

// allowNote spends one of the hour's notifications.
func (s *Service) allowNote() bool {
	s.noteMu.Lock()
	defer s.noteMu.Unlock()
	now := s.now()
	cut := now.Add(-time.Hour)
	kept := s.sent[:0]
	for _, t := range s.sent {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	s.sent = kept
	if len(s.sent) >= s.conf().Notify.MaxPerHour {
		return false
	}
	s.sent = append(s.sent, now)
	return true
}

// notify sends n by the configured channels.
func (s *Service) notify(n Notification) {
	if s.notifyHook != nil {
		s.notifyHook(n)
	}
	if s.desktopOn() {
		if err := desktopNotify(n.Title, n.Body); err != nil {
			s.metrics.notifications.WithLabelValues("desktop", "error").Inc()
			s.log.Warn("desktop notification failed", "err", err)
		} else {
			s.metrics.notifications.WithLabelValues("desktop", "sent").Inc()
		}
	}
	if len(s.conf().Notify.Command) > 0 {
		ctx, cancel := context.WithTimeout(s.runCtx, 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, s.conf().Notify.Command[0], s.conf().Notify.Command[1:]...)
		cmd.Env = os.Environ()
		for _, pre := range []string{"GNEWS_", "NEWSPAPER_"} { // NEWSPAPER_ for hooks written before 1.0
			cmd.Env = append(cmd.Env, pre+"WATCH="+n.Watch, pre+"TITLE="+n.Title, pre+"BODY="+n.Body,
				pre+"URL="+n.URL, fmt.Sprintf("%sCOUNT=%d", pre, n.Count))
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			s.metrics.notifications.WithLabelValues("command", "error").Inc()
			s.log.Warn("notify command failed", "err", err, "output", strings.TrimSpace(string(out)))
		} else {
			s.metrics.notifications.WithLabelValues("command", "sent").Inc()
		}
	}
}

// desktopNotify sends a desktop notification; a variable for tests.
var desktopNotify = func(title, body string) error {
	beeep.AppName = "newspaper"
	return beeep.Notify(title, body, "")
}

// desktopReachable reports whether a desktop session is likely to show
// notifications.
func desktopReachable() bool {
	switch runtime.GOOS {
	case "darwin", "windows":
		return true
	}
	return os.Getenv("DBUS_SESSION_BUS_ADDRESS") != "" || os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("DISPLAY") != ""
}

// desktopOn reports whether notifications go to the desktop: notify.enabled
// and notify.desktop, which defaults to whether a desktop session was found
// when the service started.
func (s *Service) desktopOn() bool {
	n := s.conf().Notify
	switch {
	case !*n.Enabled:
		return false
	case n.Desktop != nil:
		return *n.Desktop
	}
	return s.desktopFound
}
