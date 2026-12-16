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
// organisation, place or other name, by type and normalised name.
type Entity struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	Type      string    `gorm:"uniqueIndex:idx_entity_key;not null" json:"type"` // PERSON, ORG, LOCATION or MISC
	Key       string    `gorm:"uniqueIndex:idx_entity_key;not null" json:"key"`  // the name, lower-cased
	Name      string    `json:"name"`                                            // as most recently written
	Articles  int       `gorm:"index" json:"articles"`                           // articles that mention it
	Mentions  int       `json:"mentions"`                                        // mentions over those articles
	FirstSeen time.Time `gorm:"index" json:"first_seen"`
	LastSeen  time.Time `gorm:"index" json:"last_seen"`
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
			ent := Entity{Type: e.Type, Key: strings.ToLower(name), Name: name, FirstSeen: now, LastSeen: now}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "type"}, {Name: "key"}},
				DoUpdates: clause.Assignments(map[string]any{"name": name, "last_seen": now}),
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
		Where("a.created_at >= ?", since).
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
	var out []Entity
	err := s.db.Where(`key LIKE ? ESCAPE '\'`, "%"+escapeLike(strings.ToLower(strings.TrimSpace(text)))+"%").
		Order("articles DESC").Limit(limit).Find(&out).Error
	return out, err
}

// EntityStories returns up to limit stories whose articles mention the
// entity named name (case ignored), most recently active first.
func (s *Store) EntityStories(name string, limit int) ([]Story, error) {
	if limit <= 0 {
		limit = 50
	}
	var out []Story
	err := s.db.Where(`id IN (SELECT ss.story_id FROM story_sources ss
			JOIN article_entities ae ON ae.article_id = ss.article_id
			JOIN entities e ON e.id = ae.entity_id WHERE e.key = ?)`, strings.ToLower(strings.TrimSpace(name))).
		Order("last_seen DESC").Limit(limit).Find(&out).Error
	return out, err
}
