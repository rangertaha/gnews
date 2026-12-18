// SPDX-License-Identifier: MIT

package store

import (
	"math"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// Counts counts what the database holds.
type Counts struct {
	Articles  int64 `json:"articles"`
	Stories   int64 `json:"stories"`
	Entities  int64 `json:"entities"`
	Sites     int64 `json:"sites"`   // distinct sites with saved articles
	Sources   int64 `json:"sources"` // news sources the server knows
	Feeds     int64 `json:"feeds"`
	CrawlRuns int64 `json:"crawl_runs"`
	Failures  int64 `json:"failures"`
	Watches   int64 `json:"watches"`
	// Training pages: Pending are not labelled yet, Reviewed are, and
	// Rejected are those labelled not an article.
	Pending  int64 `json:"pending"`
	Reviewed int64 `json:"reviewed"`
	Rejected int64 `json:"rejected"`
}

// Counts returns the database's counts.
func (s *Store) Counts() (Counts, error) {
	var st Counts
	for _, q := range []struct {
		dst *int64
		sql string
	}{
		{&st.Articles, "SELECT COUNT(*) FROM articles"},
		{&st.Stories, "SELECT COUNT(*) FROM stories"},
		{&st.Entities, "SELECT COUNT(*) FROM entities"},
		{&st.Sites, "SELECT COUNT(DISTINCT site) FROM articles"},
		{&st.Sources, "SELECT COUNT(*) FROM sites"},
		{&st.Feeds, "SELECT COUNT(*) FROM feeds"},
		{&st.CrawlRuns, "SELECT COUNT(*) FROM runs"},
		{&st.Failures, "SELECT COUNT(*) FROM failures"},
		{&st.Watches, "SELECT COUNT(*) FROM watches"},
		{&st.Pending, "SELECT COUNT(*) FROM samples WHERE labeled IS NULL"},
		{&st.Reviewed, "SELECT COUNT(*) FROM samples WHERE labeled IS NOT NULL"},
		{&st.Rejected, "SELECT COUNT(*) FROM samples WHERE labeled IS NOT NULL AND rejected"},
	} {
		if err := s.read().Raw(q.sql).Scan(q.dst).Error; err != nil {
			return st, err
		}
	}
	return st, nil
}

// relatedWindow is how many of an entity's latest articles RelatedEntities
// looks at.
const relatedWindow = 500

// Related is an entity named with another.
type Related struct {
	Entity   Entity  `json:"entity"`
	Together int     `json:"together"` // articles naming both, of the window
	Score    float64 `json:"score"`    // together × PMI
}

// RelatedEntities returns the entities most associated with id: named with
// it at least twice in its latest relatedWindow articles, scored by how
// often times how much more than chance (pointwise mutual information over
// the saved articles), so a publisher every article names does not come
// first. role keeps only links of that role ("author" for the writers
// covering it, "publisher").
func (s *Store) RelatedEntities(id uint, role string, limit int) ([]Related, error) {
	if limit <= 0 {
		limit = 20
	}
	var window int64
	if err := s.read().Raw("SELECT COUNT(*) FROM (SELECT article FROM mentions WHERE entity = ? ORDER BY article DESC LIMIT ?)",
		id, relatedWindow).Scan(&window).Error; err != nil {
		return nil, err
	}
	var total int64
	if err := s.read().Raw("SELECT COUNT(*) FROM articles").Scan(&total).Error; err != nil {
		return nil, err
	}
	if window == 0 || total == 0 {
		return []Related{}, nil
	}
	roleSQL, args := "", []any{id, relatedWindow, id}
	if role != "" {
		roleSQL, args = " AND m.role = ?", append(args, role)
	}
	var rows []struct {
		Entity   uint
		Together int
		Overall  int
	}
	err := s.read().Raw(`WITH recent AS (SELECT article FROM mentions WHERE entity = ? ORDER BY article DESC LIMIT ?),
		pairs AS (SELECT m.entity, COUNT(*) AS together FROM mentions m JOIN recent r ON m.article = r.article
			WHERE m.entity <> ?`+roleSQL+` GROUP BY m.entity HAVING COUNT(*) >= 2)
		SELECT p.entity, p.together, (SELECT COUNT(*) FROM mentions o WHERE o.entity = p.entity) AS overall
		FROM pairs p ORDER BY p.together DESC LIMIT 2000`, args...).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]Related, 0, len(rows))
	ids := make([]uint, 0, len(rows))
	for _, r := range rows {
		if r.Overall == 0 {
			continue
		}
		// P(b | a) / P(b): how much likelier b is in a's articles.
		pmi := math.Log((float64(r.Together) / float64(window)) / (float64(r.Overall) / float64(total)))
		if pmi <= 0 {
			continue
		}
		out = append(out, Related{Entity: Entity{ID: r.Entity}, Together: r.Together, Score: math.Round(float64(r.Together)*pmi*1000) / 1000})
		ids = append(ids, r.Entity)
	}
	var ents []Entity
	if err := s.read().Where("id IN ?", ids).Find(&ents).Error; err != nil {
		return nil, err
	}
	byID := make(map[uint]Entity, len(ents))
	for _, e := range ents {
		byID[e.ID] = e
	}
	keep := out[:0]
	for _, r := range out {
		if e, ok := byID[r.Entity.ID]; ok {
			r.Entity = e
			keep = append(keep, r)
		}
	}
	sortRelated(keep)
	if len(keep) > limit {
		keep = keep[:limit]
	}
	return keep, nil
}

func sortRelated(r []Related) {
	for i := 1; i < len(r); i++ {
		for j := i; j > 0 && (r[j].Score > r[j-1].Score || r[j].Score == r[j-1].Score && r[j].Together > r[j-1].Together); j-- {
			r[j], r[j-1] = r[j-1], r[j]
		}
	}
}

// Figure is one measure in a quality report: a share from 0 to 1 or a
// count, and what it measures.
type Figure struct {
	Value float64 `json:"value"`
	About string  `json:"about"`
}

// QualityReport is how well the saved data is extracted, by section
// (articles, urls, entities, topics), from the database alone.
type QualityReport map[string]map[string]Figure

// reportSample is how many of the newest articles the checks that read
// article text look at.
const reportSample = 300

var (
	bannerRE = regexp.MustCompile(`(?i)\b(accept (all )?cookies|cookie (policy|settings|preferences)|we use cookies|subscribe (now|today|to continue)|already a subscriber|sign up for our newsletter|disable your ad ?blocker|enable javascript)\b`)
	// sectionTopic maps a URL path section to the IPTC Media Topic it names.
	sectionTopic = map[string]string{
		"politics": "11000000", "election": "11000000", "elections": "11000000",
		"sport": "15000000", "sports": "15000000", "football": "15000000", "soccer": "15000000",
		"business": "04000000", "economy": "04000000", "money": "04000000", "markets": "04000000", "finance": "04000000",
		"health": "07000000", "science": "13000000", "technology": "13000000", "tech": "13000000",
		"culture": "01000000", "arts": "01000000", "entertainment": "01000000", "music": "01000000", "movies": "01000000",
		"crime": "02000000", "weather": "17000000", "education": "05000000",
		"environment": "06000000", "climate": "06000000", "religion": "12000000",
	}
)

// QualityReport computes the quality report. rootOf returns an IPTC
// topic's top-level code.
func (s *Store) QualityReport(now time.Time, rootOf func(code string) string) (QualityReport, error) {
	r := QualityReport{"articles": {}, "urls": {}, "entities": {}, "topics": {}}
	var n int64
	if err := s.read().Raw("SELECT COUNT(*) FROM articles").Scan(&n).Error; err != nil {
		return nil, err
	}
	share := func(sql string, args ...any) (float64, error) {
		if n == 0 {
			return 0, nil
		}
		var c int64
		err := s.read().Raw(sql, args...).Scan(&c).Error
		return math.Round(float64(c)/float64(n)*10000) / 10000, err
	}
	for _, f := range []struct{ name, sql, about string }{
		{"title", "SELECT COUNT(*) FROM articles WHERE title <> ''", "share of articles with a title"},
		{"date", "SELECT COUNT(*) FROM articles WHERE published IS NOT NULL", "share with a publish date"},
		{"authors", "SELECT COUNT(*) FROM articles WHERE authors NOT IN ('', 'null', '[]')", "share with authors"},
		{"image", "SELECT COUNT(*) FROM articles WHERE image <> ''", "share with a top image"},
		{"language", "SELECT COUNT(*) FROM articles WHERE language <> ''", "share with a language"},
		{"full_text", "SELECT COUNT(*) FROM articles WHERE words >= 150", "share with a text of at least 150 words"},
		{"short_text", "SELECT COUNT(*) FROM articles WHERE words < 50", "share with under 50 words: teasers or failed extraction"},
		{"duplicate_texts", "SELECT COUNT(*) FROM articles WHERE fingerprint <> '' AND fingerprint IN (SELECT fingerprint FROM articles WHERE fingerprint <> '' GROUP BY fingerprint HAVING COUNT(*) > 1)", "share whose text is the same as another saved page's"},
	} {
		v, err := share(f.sql)
		if err != nil {
			return nil, err
		}
		r["articles"][f.name] = Figure{v, f.about}
	}
	v, err := share("SELECT COUNT(*) FROM articles WHERE published > ?", now.Add(24*time.Hour))
	if err != nil {
		return nil, err
	}
	r["articles"]["future_dates"] = Figure{v, "share dated more than a day ahead"}
	r["articles"]["count"] = Figure{float64(n), "saved articles"}

	// Checks that read the text, on the newest articles.
	var recent []Article
	if err := s.read().Order("id DESC").Limit(reportSample).Find(&recent).Error; err != nil {
		return nil, err
	}
	texts := make(map[uint]string, len(recent))
	banners := 0
	for i := range recent {
		t, err := s.readText(recent[i].URL)
		if err != nil {
			continue
		}
		texts[recent[i].ID] = strings.ToLower(recent[i].Title + "\n" + t)
		if bannerRE.MatchString(t) {
			banners++
		}
	}
	if len(texts) > 0 {
		r["articles"]["banners"] = Figure{ratio(banners, len(texts)), "share of the newest articles' texts with a cookie, subscription or ad-blocker banner"}
	}

	// URLs: of the pages downloaded as articles, how many were.
	var notArticle, canonDup int64
	saved := n
	if err := s.read().Raw("SELECT COUNT(*) FROM failures WHERE cause = 'not_article'").Scan(&notArticle).Error; err != nil {
		return nil, err
	}
	if saved+notArticle > 0 {
		r["urls"]["articles"] = Figure{ratio(int(saved), int(saved+notArticle)), "of the links downloaded as articles, the share that were (link model precision)"}
	}
	if err := s.read().Raw("SELECT COUNT(*) FROM articles WHERE canonical <> '' AND canonical IN (SELECT canonical FROM articles WHERE canonical <> '' GROUP BY canonical HAVING COUNT(*) > 1)").Scan(&canonDup).Error; err != nil {
		return nil, err
	}
	if n > 0 {
		r["urls"]["duplicates"] = Figure{ratio(int(canonDup), int(n)), "share of articles saved under more than one URL (same canonical URL)"}
	}

	// Entities: grounding in the newest articles, and junk names.
	if len(texts) > 0 {
		ids := make([]uint, 0, len(texts))
		for id := range texts {
			ids = append(ids, id)
		}
		var rows []struct {
			Article uint
			Name    string
			Role    string
		}
		if err := s.read().Raw("SELECT m.article, e.name, m.role FROM mentions m JOIN entities e ON e.id = m.entity WHERE m.article IN ?", ids).Scan(&rows).Error; err != nil {
			return nil, err
		}
		found, all := 0, 0
		for _, row := range rows {
			if row.Role != "" { // bylines and publishers come from metadata
				continue
			}
			all++
			if strings.Contains(texts[row.Article], strings.ToLower(row.Name)) {
				found++
			}
		}
		if all > 0 {
			r["entities"]["grounded"] = Figure{ratio(found, all), "share of entity names in the newest articles found in the text of the article they were taken from"}
		}
	}
	var names []struct {
		Name     string
		Articles int
	}
	if err := s.read().Raw("SELECT name, articles FROM entities ORDER BY articles DESC LIMIT 1000").Scan(&names).Error; err != nil {
		return nil, err
	}
	junk := 0
	for _, e := range names {
		if junkName(e.Name) {
			junk++
		}
	}
	if len(names) > 0 {
		r["entities"]["junk_top1000"] = Figure{ratio(junk, len(names)), "share of the 1,000 most mentioned entities whose name looks like junk (digits, lower case, too long, punctuation)"}
	}
	var ents int64
	if err := s.read().Raw("SELECT COUNT(*) FROM entities").Scan(&ents).Error; err != nil {
		return nil, err
	}
	r["entities"]["count"] = Figure{float64(ents), "named entities"}

	// Topics: coverage and agreement with the URL's section.
	tagged, err := share("SELECT COUNT(DISTINCT owner) FROM topics WHERE kind = 'article'")
	if err != nil {
		return nil, err
	}
	r["topics"]["tagged"] = Figure{tagged, "share of articles tagged with an IPTC topic"}
	var withTopics []struct {
		URL  string
		Code string
	}
	if err := s.read().Raw("SELECT a.url, t.code FROM articles a JOIN topics t ON t.kind = 'article' AND t.owner = a.id ORDER BY a.id DESC LIMIT 20000").Scan(&withTopics).Error; err != nil {
		return nil, err
	}
	agree, labelled := map[string]bool{}, map[string]string{}
	for _, row := range withTopics {
		want, ok := labelled[row.URL]
		if !ok {
			want = urlSectionTopic(row.URL)
			labelled[row.URL] = want
		}
		if want != "" && rootOf(row.Code) == want {
			agree[row.URL] = true
		}
	}
	total := 0
	for _, want := range labelled {
		if want != "" {
			total++
		}
	}
	if total > 0 {
		r["topics"]["section_agreement"] = Figure{ratio(len(agree), total), "of tagged articles whose URL names a section (/politics/, /sport/…), the share with a topic under that section's top-level topic"}
	}
	return r, nil
}

func ratio(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return math.Round(float64(a)/float64(b)*10000) / 10000
}

// urlSectionTopic is the top-level IPTC topic a URL's path section names,
// or "".
func urlSectionTopic(u string) string {
	if i := strings.Index(u, "://"); i >= 0 {
		u = u[i+3:]
	}
	parts := strings.Split(strings.ToLower(u), "/")
	for _, p := range parts[1:min(len(parts), 4)] {
		if code, ok := sectionTopic[p]; ok {
			return code
		}
	}
	return ""
}

// junkName reports whether an entity name looks like junk: no letters, a
// digit run, all lower case, more than six words, or URL or markup bits.
func junkName(name string) bool {
	letters, upper, digits := 0, 0, 0
	for _, r := range name {
		switch {
		case unicode.IsLetter(r):
			letters++
			if unicode.IsUpper(r) {
				upper++
			}
		case unicode.IsDigit(r):
			digits++
		}
	}
	switch {
	case letters < 2, digits > 2, upper == 0 && hasCase(name), len(strings.Fields(name)) > 6,
		strings.ContainsAny(name, "<>{}|@#=/\\"), strings.Contains(strings.ToLower(name), "http"):
		return true
	}
	return false
}

// hasCase reports whether a name is in a script with upper and lower case.
func hasCase(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return unicode.ToUpper(r) != unicode.ToLower(r)
		}
	}
	return false
}

// SiteProfile is what the server learned about one site: its source
// record and ranking, what its saved articles carry, why its pages
// failed, and its feeds. Nil when the server knows nothing about it.
func (s *Store) SiteProfile(domain string) (map[string]any, error) {
	domain = strings.TrimPrefix(strings.ToLower(domain), "www.")
	out := map[string]any{}
	if src, err := s.GetNewsSource(domain); err == nil {
		out["source"] = src
	}
	var a struct {
		Articles, Titled, Dated, Authored, Imaged, Full int64
		Words                                           float64
		Latest                                          *string
	}
	if err := s.read().Raw(`SELECT COUNT(*) AS articles, SUM(title <> '') AS titled, SUM(published IS NOT NULL) AS dated,
		SUM(authors NOT IN ('', 'null', '[]')) AS authored, SUM(image <> '') AS imaged, SUM(words >= 150) AS full,
		COALESCE(AVG(words), 0) AS words, MAX(created) AS latest FROM articles WHERE site = ?`, domain).Scan(&a).Error; err != nil {
		return nil, err
	}
	if a.Articles > 0 {
		n := int(a.Articles)
		out["articles"] = map[string]any{
			"count": a.Articles, "latest": a.Latest, "mean_words": math.Round(a.Words),
			"field_shares": map[string]float64{"title": ratio(int(a.Titled), n), "date": ratio(int(a.Dated), n),
				"authors": ratio(int(a.Authored), n), "image": ratio(int(a.Imaged), n), "full_text": ratio(int(a.Full), n)},
		}
	}
	var causes []struct {
		Cause string
		N     int
	}
	if err := s.read().Raw("SELECT cause, COUNT(*) AS n FROM failures WHERE host = ? OR host = ? GROUP BY cause ORDER BY n DESC",
		domain, "www."+domain).Scan(&causes).Error; err != nil {
		return nil, err
	}
	if len(causes) > 0 {
		m := map[string]int{}
		for _, c := range causes {
			m[c.Cause] = c.N
		}
		out["failures"] = m
	}
	if feeds, err := s.ListFeeds(domain, ""); err == nil && len(feeds) > 0 {
		out["feeds"] = feeds
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}
