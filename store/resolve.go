// SPDX-License-Identifier: MIT

package store

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Entity resolution maps each name an article writes to one entity in the
// database, choosing an existing one only with a clear lead and creating a
// new one otherwise. The algorithm and its constants are shared with
// newspaper-rs, so both resolve the same way:
//
//  1. Within the article, short forms join the full name they stand for
//     ("Biden" and "President Biden" with "Joe Biden", "WHO" with "World
//     Health Organization"), unless they fit two.
//  2. Candidates are the entities whose names (EntityName) any form of the
//     group hits, with a compatible type.
//  3. Each scores nameWeight × typeFactor × (0.5 + 0.5 × context) + 0.05 ×
//     prior, where context is the mean of whichever signals exist (article
//     vector vs the entity's, article topics vs the entity's, co-mentions
//     with the article's other entities), 0.5 with none.
//  4. The best links if it scores resolveMin and leads by resolveLead, or
//     if its key is the group's and the type matches; otherwise a new
//     entity is made.
const (
	resolveMin     = 0.6
	resolveLead    = 0.1
	weightWritten  = 1.0
	weightDerived  = 0.7
	typeMISCFactor = 0.8
	mergeMinCosine = 0.85
	mergeMinLead   = 0.05
	mergeMinCount  = 3
)

// EntityName is one written form of an entity, by MatchKey: its name, an
// alias, or a derived short form (surname, initials). Resolution looks
// names up here.
type EntityName struct {
	Name     string  `gorm:"primaryKey" json:"name"` // MatchKey of the form
	EntityID uint    `gorm:"primaryKey;autoIncrement:false;index" json:"entity_id"`
	Type     string  `gorm:"index" json:"type"`
	Weight   float64 `json:"weight"`   // 1 written in full, 0.7 derived
	Articles int     `json:"articles"` // articles that used this form for it
}

// honorifics are titles written before a person's name.
var honorifics = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`mr mrs ms miss mx dr prof professor sir dame lord lady president vice
		prime minister chancellor secretary sen senator rep representative gov governor mayor judge justice
		gen general col colonel capt captain lt pope king queen prince princess sheikh rev reverend father
		chief speaker ambassador coach officer detective sgt sergeant former`) {
		honorifics[w] = true
	}
}

// orgStop words are skipped in an organisation's initials.
var orgStop = map[string]bool{"of": true, "the": true, "for": true, "and": true, "&": true, "on": true,
	"in": true, "de": true, "du": true, "la": true, "le": true, "der": true, "des": true, "für": true}

// legalSuffix words end a company's formal name.
var legalSuffix = map[string]bool{"inc": true, "ltd": true, "llc": true, "plc": true, "corp": true,
	"co": true, "group": true, "sa": true, "ag": true, "gmbh": true}

// canonical maps names recognisers write in several ways, or with the
// wrong type, to one name and type (shared with newspaper-rs).
var canonical = map[string][2]string{
	"us": {"United States", "LOCATION"}, "usa": {"United States", "LOCATION"},
	"united states": {"United States", "LOCATION"}, "united states of america": {"United States", "LOCATION"},
	"america": {"United States", "LOCATION"},
	"uk":      {"United Kingdom", "LOCATION"}, "united kingdom": {"United Kingdom", "LOCATION"},
	"britain": {"United Kingdom", "LOCATION"}, "great britain": {"United Kingdom", "LOCATION"},
	"white house": {"White House", "ORG"}, "congress": {"Congress", "ORG"}, "senate": {"Senate", "ORG"},
	"pentagon": {"Pentagon", "ORG"}, "kremlin": {"Kremlin", "ORG"},
}

// notNames are acronyms and terms recognisers take for organisations.
var notNames = map[string]bool{"ai": true, "ceo": true, "cfo": true, "coo": true, "gdp": true, "covid": true,
	"covid 19": true, "tv": true, "pm": true, "am": true, "pc": true, "faq": true, "ok": true, "llc": true,
	"inc": true, "ltd": true, "esg": true, "ipo": true, "vr": true, "ar": true}

// canonicalEntity gives the shared name and type of a cleaned name, and
// false for a term that is not a name.
func canonicalEntity(name, typ string) (string, string, bool) {
	k := EntityKey(name)
	if c, ok := canonical[k]; ok {
		return c[0], c[1], true
	}
	if notNames[k] && typ != "PERSON" {
		return "", "", false
	}
	return name, typ, true
}

// MatchKey is the key names are matched on: EntityKey with accents folded
// ("Macrón" matches "Macron") and, for a person, leading titles dropped
// ("President Joe Biden" is "joe biden"; one word is always kept).
func MatchKey(name, typ string) string {
	k := foldMarks(EntityKey(name))
	if typ == "PERSON" {
		w := strings.Fields(k)
		for len(w) > 1 && honorifics[w[0]] {
			w = w[1:]
		}
		k = strings.Join(w, " ")
	}
	return k
}

func foldMarks(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(s) {
		if !unicode.Is(unicode.Mn, r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// displayName drops a person's leading titles from the name as written.
func displayName(name, typ string) string {
	if typ != "PERSON" {
		return name
	}
	w := strings.Fields(name)
	for len(w) > 1 && honorifics[strings.Trim(strings.ToLower(w[0]), ".")] {
		w = w[1:]
	}
	return strings.Join(w, " ")
}

// acronym is an organisation's initials ("world health organization" is
// "who"), or "" for fewer than two.
func acronym(key string) string {
	var b strings.Builder
	for _, x := range strings.Fields(key) {
		if !orgStop[x] {
			b.WriteRune([]rune(x)[0])
		}
	}
	if b.Len() < 2 {
		return ""
	}
	return b.String()
}

// derivedForms are the short forms of a full name: a person's surname
// (three letters or more) and first initial with surname; an
// organisation's initials and its name without a legal suffix.
func derivedForms(key, typ string) []string {
	w := strings.Fields(key)
	if len(w) < 2 {
		return nil
	}
	var out []string
	switch typ {
	case "PERSON":
		last := w[len(w)-1]
		if len([]rune(last)) >= 3 {
			out = append(out, last)
		}
		out = append(out, string([]rune(w[0])[0])+" "+last)
	case "ORG":
		if a := acronym(key); a != "" && a != key {
			out = append(out, a)
		}
		if legalSuffix[w[len(w)-1]] {
			out = append(out, strings.Join(w[:len(w)-1], " "))
		}
	}
	return out
}

// shortFor reports whether short is a short form of long, a name of type
// typ: a person's surname, or words of it in order ending in the surname;
// an organisation's initials.
func shortFor(short, long, typ string) bool {
	if short == long || len(short) >= len(long) {
		return false
	}
	sw, lw := strings.Fields(short), strings.Fields(long)
	switch typ {
	case "PERSON":
		if len(lw) < 2 || sw[len(sw)-1] != lw[len(lw)-1] {
			return false
		}
		if len(sw) == 1 {
			return len([]rune(sw[0])) >= 3
		}
		i := 0
		for _, w := range lw {
			if i < len(sw) && (w == sw[i] || len(sw[i]) == 1 && strings.HasPrefix(w, sw[i])) {
				i++
			}
		}
		return i == len(sw)
	case "ORG", "MISC":
		return len(sw) == 1 && acronym(long) == short
	}
	return false
}

func compatible(a, b string) bool { return a == b || a == "MISC" || b == "MISC" }

// group is one entity as an article wrote it: its fullest name and every
// form the article used for it.
type group struct {
	typ, name, key string // the fullest form: type, display name, MatchKey
	role           string // "author", "publisher" or ""
	forms          []string
	count          int
}

// groupMentions merges an article's short forms into the one full name
// each stands for (step 1).
func groupMentions(in []group) []group {
	sort.SliceStable(in, func(i, j int) bool { return len(in[i].key) > len(in[j].key) })
	var out []group
	for _, m := range in {
		host := -1
		for i := range out {
			o := &out[i]
			if o.key == m.key && compatible(o.typ, m.typ) {
				host = i
				break
			}
			if (o.typ == m.typ || m.typ == "MISC") && shortFor(m.key, o.key, o.typ) {
				if host >= 0 {
					host = -2 // fits two: stays its own
					break
				}
				host = i
			}
		}
		if host >= 0 {
			o := &out[host]
			o.count += m.count
			o.forms = appendUniq(o.forms, m.key)
			if o.role == "" || m.role == "author" {
				if m.role != "" {
					o.role = m.role
				}
			}
			continue
		}
		m.forms = []string{m.key}
		out = append(out, m)
	}
	return out
}

func appendUniq(xs []string, x string) []string {
	for _, y := range xs {
		if y == x {
			return xs
		}
	}
	return append(xs, x)
}

// articleSignals are what an article offers as context: its vector and
// its topics (when it has them yet).
type articleSignals struct {
	vector []float32
	topics map[string]float32
}

func loadSignals(tx *gorm.DB, articleID uint) articleSignals {
	var sig articleSignals
	var v Vector
	if tx.Where("kind = ? AND owner = ?", KindArticle, articleID).Limit(1).Find(&v).Error == nil && v.Owner != 0 {
		sig.vector = DecodeVector(v.Vector)
	}
	var ts []Topic
	if tx.Where("kind = ? AND owner = ?", KindArticle, articleID).Find(&ts).Error == nil && len(ts) > 0 {
		sig.topics = map[string]float32{}
		for _, t := range ts {
			sig.topics[t.Code] = t.Score
		}
	}
	return sig
}

// resolution is how one group was resolved, for metrics and tests.
type resolution struct {
	entity *Entity
	how    string // "exact", "scored", "new"
	score  float64
}

// resolveGroup picks the entity a group is (steps 2–4), or returns nil
// for a new one.
// coOccurWindow is how many of a candidate entity's latest articles its
// co-occurrence with the other names of an article is counted over.
const coOccurWindow = 200

func resolveGroup(tx *gorm.DB, g group, sig articleSignals, others []uint) (resolution, error) {
	var names []EntityName
	if err := tx.Where("name IN ?", g.forms).Find(&names).Error; err != nil {
		return resolution{}, err
	}
	weight := map[uint]float64{}
	for _, n := range names {
		if compatible(n.Type, g.typ) && n.Weight > weight[n.EntityID] {
			weight[n.EntityID] = n.Weight
		}
	}
	if len(weight) == 0 {
		return resolution{how: "new"}, nil
	}
	ids := make([]uint, 0, len(weight))
	for id := range weight {
		ids = append(ids, id)
	}
	var ents []Entity
	if err := tx.Where("id IN ?", ids).Find(&ents).Error; err != nil {
		return resolution{}, err
	}
	// The rules that need no scoring come first, so the context queries
	// below run only for names they leave undecided.
	// A lone surname ("Trump", typed a person or not typed) is the one
	// person of the candidates whose full name ends in it. "Johnson",
	// with Boris and Mike, stays undecided and goes on to scoring.
	if !strings.Contains(g.key, " ") && (g.typ == "PERSON" || g.typ == "MISC") {
		var person *Entity
		n := 0
		for i := range ents {
			e := &ents[i]
			if !compatible(e.Type, g.typ) {
				continue
			}
			if k := MatchKey(e.Name, e.Type); e.Type == "PERSON" && strings.Contains(k, " ") && shortFor(g.key, k, e.Type) {
				person = e
				n++
			}
		}
		if n == 1 {
			e := *person
			return resolution{&e, "surname", weight[e.ID]}, nil
		}
	}
	for i := range ents { // the full name, written the same way, with the same type
		if e := ents[i]; e.Type == g.typ && MatchKey(e.Name, e.Type) == g.key {
			return resolution{&e, "exact", weight[e.ID]}, nil
		}
	}
	// The same name with a type one side only guessed (MISC): one entity,
	// not one per type. The one with most articles wins a tie.
	var same *Entity
	for i := range ents {
		e := &ents[i]
		if (e.Type == "MISC") != (g.typ == "MISC") && MatchKey(e.Name, g.typ) == g.key && (same == nil || e.Articles > same.Articles) {
			same = e
		}
	}
	if same != nil {
		e := *same
		return resolution{&e, "exact", weight[e.ID]}, nil
	}
	co := map[uint]int{}
	if len(others) > 0 {
		// Over each candidate's latest coOccurWindow articles, read in
		// order from idx_mentions_recent: a name in the news every day
		// would otherwise join every article it was ever in, and a save
		// grew slower with every article saved.
		for _, id := range ids {
			var n int
			if err := tx.Raw(`SELECT COUNT(DISTINCT b.entity) FROM
				(SELECT article FROM mentions INDEXED BY idx_mentions_recent WHERE entity = ? ORDER BY article DESC LIMIT ?) a
				JOIN mentions b ON b.article = a.article
				WHERE b.entity IN ?`, id, coOccurWindow, others).Scan(&n).Error; err != nil {
				return resolution{}, err
			}
			if n > 0 {
				co[id] = n
			}
		}
	}
	var centroids map[uint][]float32
	if len(sig.vector) > 0 {
		var vs []Vector
		if err := tx.Where("kind = ? AND owner IN ?", KindEntity, ids).Find(&vs).Error; err != nil {
			return resolution{}, err
		}
		centroids = map[uint][]float32{}
		for _, v := range vs {
			centroids[v.Owner] = DecodeVector(v.Vector)
		}
	}
	var etopics map[uint]map[string]float32
	if len(sig.topics) > 0 {
		var ts []Topic
		if err := tx.Where("kind = ? AND owner IN ?", KindEntity, ids).Find(&ts).Error; err != nil {
			return resolution{}, err
		}
		etopics = map[uint]map[string]float32{}
		for _, t := range ts {
			if etopics[t.Owner] == nil {
				etopics[t.Owner] = map[string]float32{}
			}
			etopics[t.Owner][t.Code] = t.Score
		}
	}
	type scored struct {
		e     Entity
		score float64
	}
	var cs []scored
	for _, e := range ents {
		tf := 1.0
		if e.Type != g.typ {
			if !compatible(e.Type, g.typ) {
				continue
			}
			tf = typeMISCFactor
		}
		var ctx []float64
		if c, ok := centroids[e.ID]; ok {
			ctx = append(ctx, math.Max(0, cosine(sig.vector, c)))
		}
		if t, ok := etopics[e.ID]; ok {
			ctx = append(ctx, math.Max(0, mapCosine(sig.topics, t)))
		}
		if len(others) > 0 {
			ctx = append(ctx, math.Min(1, float64(co[e.ID])/float64(min(3, len(others)))))
		}
		c := 0.5
		if len(ctx) > 0 {
			c = 0
			for _, x := range ctx {
				c += x
			}
			c /= float64(len(ctx))
		}
		prior := math.Min(1, math.Log1p(float64(e.Articles))/math.Log(1001))
		cs = append(cs, scored{e, weight[e.ID]*tf*(0.5+0.5*c) + 0.05*prior})
	}
	if len(cs) == 0 {
		return resolution{how: "new"}, nil
	}
	sort.Slice(cs, func(i, j int) bool {
		return cs[i].score > cs[j].score || cs[i].score == cs[j].score && cs[i].e.ID < cs[j].e.ID
	})
	best := cs[0]
	second := 0.0
	if len(cs) > 1 {
		second = cs[1].score
	}
	if best.score >= resolveMin && best.score-second >= resolveLead {
		e := best.e
		return resolution{&e, "scored", best.score}, nil
	}
	return resolution{how: "new", score: best.score}, nil
}

// addNames records the forms an article used for an entity (written in
// full at weight 1, short forms at 0.7) and mirrors them into its aliases.
func addNames(tx *gorm.DB, e *Entity, g group, isNew bool) error {
	forms := map[string]float64{}
	for _, f := range g.forms {
		w := weightWritten
		if f != g.key {
			w = weightDerived
		}
		forms[f] = w
	}
	if isNew {
		for _, f := range derivedForms(g.key, g.typ) {
			if _, ok := forms[f]; !ok {
				forms[f] = weightDerived
			}
		}
	}
	changed := false
	for f, w := range forms {
		if f == "" {
			continue
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "name"}, {Name: "entity"}},
			DoUpdates: clause.Assignments(map[string]any{
				"articles": gorm.Expr("articles + 1"), "weight": gorm.Expr("MAX(weight, ?)", w)}),
		}).Create(&EntityName{Name: f, EntityID: e.ID, Type: e.Type, Weight: w, Articles: 1}).Error; err != nil {
			return err
		}
		if contains(g.forms, f) && f != e.Key && f != MatchKey(e.Name, e.Type) { // written by the article
			before := len(e.Aliases)
			e.Aliases = appendUniq(e.Aliases, f)
			changed = changed || len(e.Aliases) != before
		}
	}
	if changed {
		return tx.Model(&Entity{}).Where("id = ?", e.ID).Update("aliases", jsonText(e.Aliases)).Error
	}
	return nil
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

// indexEntities replaces the entity links of saved articles with the
// entities they carry, resolved to unique entities, and updates the
// entities' counts.
func indexEntities(tx *gorm.DB, recs []*Article, now time.Time) error {
	for _, a := range recs {
		if a.ID == 0 {
			continue
		}
		if err := unlinkArticle(tx, a.ID); err != nil {
			return err
		}
		var raw []group
		for _, e := range a.Entities {
			typ := e.Type
			name, ok := CleanEntity(e.Text, typ)
			if !ok && e.Role != "" { // a byline or publisher may be lower-case or one word
				name, ok = strings.TrimSpace(e.Text), strings.TrimSpace(e.Text) != ""
			}
			if !ok && typ == "MISC" {
				// A lone word the recogniser could not type ("Trump") is
				// kept when it is the surname of exactly one known person.
				if n, cok := CleanEntity(e.Text, "PERSON"); cok && !strings.Contains(n, " ") && soleSurname(tx, MatchKey(n, "PERSON")) {
					name, typ, ok = n, "PERSON", true
				}
			}
			if !ok {
				continue
			}
			if name, typ, ok = canonicalEntity(name, typ); !ok {
				continue
			}
			name = displayName(name, typ)
			key := MatchKey(name, typ)
			if key == "" {
				continue
			}
			raw = append(raw, group{typ: typ, name: name, key: key, role: e.Role, count: max(e.Count, 1)})
		}
		groups := groupMentions(raw)
		sig := loadSignals(tx, a.ID)
		var linked []uint
		seen := map[uint]*ArticleEntity{}
		for _, g := range groups {
			r, err := resolveGroup(tx, g, sig, linked)
			if err != nil {
				return err
			}
			e := r.entity
			isNew := e == nil
			if isNew {
				ent := Entity{Type: g.typ, Key: EntityKey(g.name), Name: g.name, FirstSeen: UTCTime{now}, LastSeen: UTCTime{now}}
				if err := tx.Clauses(clause.OnConflict{
					Columns:   []clause.Column{{Name: "type"}, {Name: "key"}},
					DoUpdates: clause.Assignments(map[string]any{"last": UTCTime{now}}),
				}).Create(&ent).Error; err != nil {
					return err
				}
				if ent.ID == 0 {
					if err := tx.Where("type = ? AND key = ?", ent.Type, ent.Key).First(&ent).Error; err != nil {
						return err
					}
				}
				e = &ent
			} else if err := tx.Model(&Entity{}).Where("id = ?", e.ID).Update("last", UTCTime{now}).Error; err != nil {
				return err
			} else if e.Type == "MISC" && g.typ != "MISC" {
				// A guessed type gives way to one a cue decided, unless the
				// name already has an entity of that type.
				var n int64
				if err := tx.Model(&Entity{}).Where("type = ? AND key = ?", g.typ, e.Key).Count(&n).Error; err != nil {
					return err
				}
				if n == 0 {
					if err := tx.Model(&Entity{}).Where("id = ?", e.ID).Update("type", g.typ).Error; err != nil {
						return err
					}
					e.Type = g.typ
				}
			}
			if err := addNames(tx, e, g, isNew); err != nil {
				return err
			}
			if l, ok := seen[e.ID]; ok {
				l.Mentions += g.count
				if l.Role == "" || g.role == "author" {
					l.Role = g.role
				}
				continue
			}
			seen[e.ID] = &ArticleEntity{ArticleID: a.ID, EntityID: e.ID, Mentions: g.count, Role: g.role}
			linked = append(linked, e.ID)
		}
		for _, id := range linked {
			l := seen[id]
			if err := tx.Create(l).Error; err != nil {
				return err
			}
			if err := tx.Model(&Entity{}).Where("id = ?", id).Updates(map[string]any{
				"articles": gorm.Expr("articles + 1"), "mentions": gorm.Expr("mentions + ?", l.Mentions),
			}).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// unlinkArticle removes an article's entity links and takes it out of the
// entities' counts.
func unlinkArticle(tx *gorm.DB, articleID uint) error {
	var old []ArticleEntity
	if err := tx.Where("article = ?", articleID).Find(&old).Error; err != nil {
		return err
	}
	for _, o := range old {
		if err := tx.Model(&Entity{}).Where("id = ?", o.EntityID).Updates(map[string]any{
			"articles": gorm.Expr("MAX(articles - 1, 0)"), "mentions": gorm.Expr("MAX(mentions - ?, 0)", o.Mentions),
		}).Error; err != nil {
			return err
		}
	}
	return tx.Where("article = ?", articleID).Delete(&ArticleEntity{}).Error
}

// ErrDifferentEntities is returned for a merge of two entities with
// different Wikidata ids.
var ErrDifferentEntities = fmt.Errorf("store: the entities have different Wikidata ids")

func qid(e Entity) string {
	if v, ok := e.Meta["wikidata"].(string); ok {
		return v
	}
	return ""
}

// MergeEntities folds entity drop into keep: its article links, names,
// counts and meta move to keep, its key joins keep's aliases, and drop is
// deleted. Entities with different Wikidata ids never merge.
func (s *Store) MergeEntities(keepID, dropID uint) error {
	if keepID == dropID {
		return nil
	}
	return s.db.Transaction(func(tx *gorm.DB) error { return mergeEntities(tx, keepID, dropID) })
}

func mergeEntities(tx *gorm.DB, keepID, dropID uint) error {
	var keep, drop Entity
	if err := tx.First(&keep, keepID).Error; err != nil {
		return err
	}
	if err := tx.First(&drop, dropID).Error; err != nil {
		return err
	}
	if a, b := qid(keep), qid(drop); a != "" && b != "" && a != b {
		return ErrDifferentEntities
	}
	var links []ArticleEntity
	if err := tx.Where("entity = ?", dropID).Find(&links).Error; err != nil {
		return err
	}
	arts, mentions := 0, 0
	for _, l := range links {
		res := tx.Model(&ArticleEntity{}).Where("article = ? AND entity = ?", l.ArticleID, keepID).
			Update("count", gorm.Expr("count + ?", l.Mentions))
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			if err := tx.Create(&ArticleEntity{ArticleID: l.ArticleID, EntityID: keepID, Mentions: l.Mentions, Role: l.Role}).Error; err != nil {
				return err
			}
			arts++
		}
		mentions += l.Mentions
	}
	if err := tx.Where("entity = ?", dropID).Delete(&ArticleEntity{}).Error; err != nil {
		return err
	}
	var names []EntityName
	if err := tx.Where("entity = ?", dropID).Find(&names).Error; err != nil {
		return err
	}
	if err := tx.Where("entity = ?", dropID).Delete(&EntityName{}).Error; err != nil {
		return err
	}
	for _, n := range names {
		if err := tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "name"}, {Name: "entity"}},
			DoUpdates: clause.Assignments(map[string]any{
				"articles": gorm.Expr("articles + ?", n.Articles), "weight": gorm.Expr("MAX(weight, ?)", n.Weight)}),
		}).Create(&EntityName{Name: n.Name, EntityID: keepID, Type: keep.Type, Weight: n.Weight, Articles: n.Articles}).Error; err != nil {
			return err
		}
	}
	aliases := keep.Aliases
	for _, a := range append([]string{drop.Key}, drop.Aliases...) {
		if a != keep.Key {
			aliases = appendUniq(aliases, a)
		}
	}
	meta := keep.Meta
	if meta == nil {
		meta = map[string]any{}
	}
	for k, v := range drop.Meta {
		if _, ok := meta[k]; !ok {
			meta[k] = v
		}
	}
	first := keep.FirstSeen
	if drop.FirstSeen.Before(first.Time) {
		first = drop.FirstSeen
	}
	if err := tx.Model(&Entity{}).Where("id = ?", keepID).Updates(map[string]any{
		"aliases": jsonText(aliases), "meta": jsonText(meta), "first": first,
		"articles": gorm.Expr("articles + ?", arts), "mentions": gorm.Expr("mentions + ?", mentions),
	}).Error; err != nil {
		return err
	}
	if err := deleteOwned(tx, KindEntity, dropID); err != nil {
		return err
	}
	return tx.Delete(&Entity{}, dropID).Error
}

// jsonText is v as JSON, for columns GORM serializes when it writes a
// whole struct but not in a single-column update.
func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// cosine is the cosine similarity of two vectors (0 when either is empty
// or they differ in length).
func cosine(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / math.Sqrt(na*nb)
}

// mapCosine is the cosine similarity of two sparse topic-score maps.
func mapCosine(a, b map[string]float32) float64 {
	var dot, na, nb float64
	for k, x := range a {
		na += float64(x) * float64(x)
		if y, ok := b[k]; ok {
			dot += float64(x) * float64(y)
		}
	}
	for _, y := range b {
		nb += float64(y) * float64(y)
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / math.Sqrt(na*nb)
}

// soleSurname reports whether key is the surname form of exactly one
// person entity with a full name.
func soleSurname(tx *gorm.DB, key string) bool {
	if len([]rune(key)) < 3 {
		return false
	}
	// Looked up by name only (the unary + keeps SQLite off the type index,
	// which every person shares), and two are enough to say "not one":
	// this ran on every save and was most of its time.
	var n int64
	tx.Raw(`SELECT COUNT(*) FROM (SELECT DISTINCT n.entity FROM names n JOIN entities e ON e.id = n.entity
		WHERE n.name = ? AND +n.type = 'PERSON' AND e.key LIKE '% %' LIMIT 2)`, key).Scan(&n)
	return n == 1
}
