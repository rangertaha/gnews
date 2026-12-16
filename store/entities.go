// SPDX-License-Identifier: MIT

package store

import (
	"strings"
	"time"
	"unicode"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Entity is one distinct named entity across saved articles: a person,
// organisation, place or other name, by type and key. The schema is shared
// with newspaper-rs: the same columns, keys (EntityKey) and time format.
type Entity struct {
	ID          uint           `gorm:"primaryKey" json:"id"`
	Type        string         `gorm:"uniqueIndex:idx_entity_key;not null" json:"type"` // PERSON, ORG, LOCATION or MISC
	Key         string         `gorm:"uniqueIndex:idx_entity_key;not null" json:"key"`  // EntityKey(name)
	Name        string         `gorm:"not null" json:"name"`                            // display name, as most recently written
	Title       string         `json:"title"`                                           // role or position, e.g. "Senate majority leader"
	Description string         `json:"description"`                                     // one line
	Aliases     []string       `gorm:"serializer:json" json:"aliases"`                  // other names (as keys); queries match them too
	Meta        map[string]any `gorm:"serializer:json" json:"meta"`                     // anything else, e.g. {"wikidata": "Q1340034"}
	Articles    int            `gorm:"index" json:"articles"`                           // articles that mention it
	Mentions    int            `json:"mentions"`                                        // mentions over those articles
	FirstSeen   UTCTime        `gorm:"index" json:"first_seen"`
	LastSeen    UTCTime        `gorm:"index" json:"last_seen"`
}

// EntityKey is an entity name's key: lower-cased, dots dropped, and every
// run of other punctuation or white space made one space, so "U.S." and
// "US" share "us" and "Jean-Luc Picard" is "jean luc picard".
func EntityKey(name string) string {
	var b strings.Builder
	space := false
	for _, r := range strings.ToLower(name) {
		switch {
		case r == '.':
		case unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r):
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
			b.WriteRune(r)
		default:
			space = true
		}
	}
	return b.String()
}

// ParseEntityQuery splits an entity query, "name" or "TYPE:name" (TYPE one
// of PERSON, ORG, LOCATION, MISC, case ignored), into its key and type.
func ParseEntityQuery(q string) (key, typ string) {
	if t, name, ok := strings.Cut(q, ":"); ok {
		switch u := strings.ToUpper(strings.TrimSpace(t)); u {
		case "PERSON", "ORG", "LOCATION", "MISC":
			return EntityKey(name), u
		}
	}
	return EntityKey(q), ""
}

// entityMatch is the SQL condition, on table alias e, for an entity whose
// key or one of whose aliases is key, of type typ if not empty.
func entityMatch(key, typ string) (string, []any) {
	cond := "(e.key = ? OR EXISTS (SELECT 1 FROM json_each(e.aliases) a WHERE a.value = ?))"
	args := []any{key, key}
	if typ != "" {
		cond += " AND e.type = ?"
		args = append(args, typ)
	}
	return cond, args
}

// ArticleEntity links an article to an entity it mentions.
type ArticleEntity struct {
	ArticleID uint `gorm:"primaryKey;autoIncrement:false" json:"article_id"`
	EntityID  uint `gorm:"primaryKey;autoIncrement:false;index" json:"entity_id"`
	Mentions  int  `json:"mentions"`
}

// leadWords are sentence words the recognizer sometimes keeps at the start
// of a name ("But House Democrats").
var leadWords = map[string]bool{
	"a": true, "an": true, "the": true, "but": true, "and": true, "or": true, "so": true, "yet": true,
	"if": true, "when": true, "while": true, "after": true, "before": true, "as": true, "at": true,
	"in": true, "on": true, "of": true, "for": true, "with": true, "from": true, "by": true,
}

// CleanEntity tidies a recognised name: it drops leading sentence words, a
// trailing possessive and surrounding punctuation, and reports false for
// what is not a name (empty, a placeholder like "NIL", lower-case, or a
// lone MISC word such as "Black").
func CleanEntity(name, typ string) (string, bool) {
	words := strings.Fields(name)
	for len(words) > 1 && leadWords[strings.ToLower(words[0])] {
		words = words[1:]
	}
	s := strings.Join(words, " ")
	s = strings.TrimSuffix(strings.TrimSuffix(s, "'s"), "’s")
	s = strings.TrimFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
	if len([]rune(s)) < 2 || strings.EqualFold(s, "nil") || strings.EqualFold(s, "null") {
		return "", false
	}
	if first := []rune(s)[0]; !unicode.IsUpper(first) && !unicode.IsNumber(first) {
		return "", false
	}
	if typ == "MISC" && !strings.Contains(s, " ") {
		return "", false
	}
	return s, true
}

// indexEntities replaces the entity links of saved articles with the
// entities they carry, and updates the entities' counts.
func indexEntities(tx *gorm.DB, recs []*Article, now time.Time) error {
	for _, a := range recs {
		if a.ID == 0 {
			continue
		}
		var old []ArticleEntity
		if err := tx.Where("article_id = ?", a.ID).Find(&old).Error; err != nil {
			return err
		}
		for _, o := range old {
			if err := tx.Model(&Entity{}).Where("id = ?", o.EntityID).Updates(map[string]any{
				"articles": gorm.Expr("MAX(articles - 1, 0)"), "mentions": gorm.Expr("MAX(mentions - ?, 0)", o.Mentions),
			}).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("article_id = ?", a.ID).Delete(&ArticleEntity{}).Error; err != nil {
			return err
		}
		seen := map[uint]int{}
		for _, e := range a.Entities {
			name, ok := CleanEntity(e.Text, e.Type)
			if !ok {
				continue
			}
			key := EntityKey(name)
			if key == "" {
				continue
			}
			ent := Entity{Type: e.Type, Key: key, Name: name, FirstSeen: UTCTime{now}, LastSeen: UTCTime{now}}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "type"}, {Name: "key"}},
				DoUpdates: clause.Assignments(map[string]any{"name": name, "last_seen": UTCTime{now}}),
			}).Create(&ent).Error; err != nil {
				return err
			}
			if ent.ID == 0 {
				if err := tx.Where("type = ? AND key = ?", ent.Type, ent.Key).First(&ent).Error; err != nil {
					return err
				}
			}
			seen[ent.ID] += max(e.Count, 1)
		}
		for id, n := range seen {
			if err := tx.Create(&ArticleEntity{ArticleID: a.ID, EntityID: id, Mentions: n}).Error; err != nil {
				return err
			}
			if err := tx.Model(&Entity{}).Where("id = ?", id).Updates(map[string]any{
				"articles": gorm.Expr("articles + 1"), "mentions": gorm.Expr("mentions + ?", n),
			}).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// TopEntities returns up to limit entities of typ ("" for any) mentioned
// in articles saved since since, most articles first.
func (s *Store) TopEntities(typ string, since time.Time, limit int) ([]Entity, error) {
	if limit <= 0 {
		limit = 50
	}
	var out []Entity
	q := s.db.Model(&Entity{}).
		Select("entities.id, entities.type, entities.key, entities.name, COUNT(*) AS articles, SUM(ae.mentions) AS mentions, entities.first_seen, entities.last_seen").
		Joins("JOIN article_entities ae ON ae.entity_id = entities.id").
		Joins("JOIN articles a ON a.id = ae.article_id").
		Where("julianday(a.created_at) >= julianday(?)", since).
		Group("entities.id").Order("articles DESC, mentions DESC").Limit(limit)
	if typ != "" {
		q = q.Where("entities.type = ?", typ)
	}
	err := q.Scan(&out).Error
	return out, err
}

// ArticleEntities returns the entities an article mentions, most first.
func (s *Store) ArticleEntities(articleID uint) ([]Entity, error) {
	var out []Entity
	err := s.db.Model(&Entity{}).Select("entities.*, ae.mentions AS mentions").
		Joins("JOIN article_entities ae ON ae.entity_id = entities.id").
		Where("ae.article_id = ?", articleID).Order("ae.mentions DESC").Scan(&out).Error
	return out, err
}

// StoryEntities returns the entities a story's articles mention, by how
// many of its articles mention each.
func (s *Store) StoryEntities(storyID uint, limit int) ([]Entity, error) {
	if limit <= 0 {
		limit = 20
	}
	var out []Entity
	err := s.db.Model(&Entity{}).
		Select("entities.id, entities.type, entities.key, entities.name, COUNT(*) AS articles, SUM(ae.mentions) AS mentions, entities.first_seen, entities.last_seen").
		Joins("JOIN article_entities ae ON ae.entity_id = entities.id").
		Joins("JOIN story_sources ss ON ss.article_id = ae.article_id").
		Where("ss.story_id = ?", storyID).
		Group("entities.id").Order("articles DESC, mentions DESC").Limit(limit).Scan(&out).Error
	return out, err
}

// FindEntities returns up to limit entities whose name contains text (case
// ignored), most-mentioned first: for looking an entity up by part of its
// name.
func (s *Store) FindEntities(text string, limit int) ([]Entity, error) {
	if limit <= 0 {
		limit = 20
	}
	key, typ := ParseEntityQuery(text)
	like := "%" + escapeLike(key) + "%"
	q := s.db.Table("entities AS e").
		Where(`(e.key LIKE ? ESCAPE '\' OR EXISTS (SELECT 1 FROM json_each(e.aliases) a WHERE a.value LIKE ? ESCAPE '\'))`, like, like)
	if typ != "" {
		q = q.Where("e.type = ?", typ)
	}
	var out []Entity
	err := q.Order("e.articles DESC").Limit(limit).Find(&out).Error
	return out, err
}

// EntityStories returns up to limit stories whose articles mention the
// entity named name (case ignored), most recently active first.
func (s *Store) EntityStories(name string, limit int) ([]Story, error) {
	if limit <= 0 {
		limit = 50
	}
	return s.FindStories(StoryQuery{Entity: name, Limit: limit})
}
