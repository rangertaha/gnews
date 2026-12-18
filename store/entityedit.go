// SPDX-License-Identifier: MIT

package store

import (
	"errors"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrEntityNotFound is returned for an entity id that is not saved.
var ErrEntityNotFound = errors.New("entity not found")

// ErrEntityExists is returned when an edit would give an entity the type
// and name of another one; merge them instead.
var ErrEntityExists = errors.New("store: another entity has that type and name; merge them instead")

// EntityTypes are the types an entity can have.
var EntityTypes = []string{"PERSON", "ORG", "LOCATION", "EVENT", "MISC"}

// EntityEdit is a change to an entity; nil and empty fields are left as
// they are.
type EntityEdit struct {
	Name, Type, Title, Description *string
	AddAliases, RemoveAliases      []string
	// Meta is merged into the entity's meta; a nil value removes its key.
	Meta map[string]any
}

// GetEntity returns one entity.
func (s *Store) GetEntity(id uint) (*Entity, error) {
	var e Entity
	err := s.read().First(&e, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrEntityNotFound
	}
	return &e, err
}

// UpdateEntity applies edit to entity id and returns it. A new name keeps
// the old one as an alias, and aliases added are matched from then on.
func (s *Store) UpdateEntity(id uint, edit EntityEdit) (*Entity, error) {
	if edit.Type != nil {
		t := strings.ToUpper(strings.TrimSpace(*edit.Type))
		if !slices.Contains(EntityTypes, t) {
			return nil, errors.New("store: type must be PERSON, ORG, LOCATION, EVENT or MISC")
		}
		edit.Type = &t
	}
	if edit.Name != nil {
		n := strings.TrimSpace(*edit.Name)
		if EntityKey(n) == "" {
			return nil, errors.New("store: the name is empty")
		}
		edit.Name = &n
	}
	err := s.write(func(tx *gorm.DB) error {
		var e Entity
		if err := tx.First(&e, id).Error; errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrEntityNotFound
		} else if err != nil {
			return err
		}
		oldKey, oldType := e.Key, e.Type
		if edit.Name != nil {
			e.Name, e.Key = *edit.Name, EntityKey(*edit.Name)
		}
		if edit.Type != nil {
			e.Type = *edit.Type
		}
		if e.Key != oldKey || edit.Type != nil {
			var n int64
			if err := tx.Model(&Entity{}).Where("type = ? AND key = ? AND id <> ?", e.Type, e.Key, id).Count(&n).Error; err != nil {
				return err
			}
			if n > 0 {
				return ErrEntityExists
			}
		}
		if e.Key != oldKey && !slices.Contains(e.Aliases, oldKey) {
			e.Aliases = append(e.Aliases, oldKey)
		}
		if edit.Title != nil {
			e.Title = strings.TrimSpace(*edit.Title)
		}
		if edit.Description != nil {
			e.Description = strings.TrimSpace(*edit.Description)
		}
		var added []string
		for _, a := range edit.AddAliases {
			if k := EntityKey(a); k != "" && k != e.Key && !slices.Contains(e.Aliases, k) {
				e.Aliases = append(e.Aliases, k)
				added = append(added, a)
			}
		}
		for _, a := range edit.RemoveAliases {
			k := EntityKey(a)
			e.Aliases = slices.DeleteFunc(e.Aliases, func(x string) bool { return x == k })
			if err := tx.Where("entity = ? AND name = ?", id, MatchKey(a, e.Type)).Delete(&EntityName{}).Error; err != nil {
				return err
			}
		}
		if len(edit.Meta) > 0 && e.Meta == nil {
			e.Meta = map[string]any{}
		}
		for k, v := range edit.Meta {
			if v == nil {
				delete(e.Meta, k)
			} else {
				e.Meta[k] = v
			}
		}
		// Edited by hand: no longer to review. The type it had before a
		// correction is kept as a label for the recogniser.
		if e.Meta == nil {
			e.Meta = map[string]any{}
		}
		e.Meta["checked"] = time.Now().UTC().Format(time.RFC3339)
		if edit.Type != nil && *edit.Type != oldType {
			e.Meta["type_was"] = oldType
		}
		if e.Aliases == nil {
			e.Aliases = []string{}
		}
		if err := tx.Model(&Entity{}).Where("id = ?", id).Updates(map[string]any{
			"name": e.Name, "key": e.Key, "type": e.Type, "title": e.Title, "description": e.Description,
			"aliases": jsonText(e.Aliases), "meta": jsonText(e.Meta),
		}).Error; err != nil {
			return err
		}
		if edit.Type != nil {
			if err := tx.Model(&EntityName{}).Where("entity = ?", id).Update("type", e.Type).Error; err != nil {
				return err
			}
		}
		// The names written by hand resolve to it from now on.
		forms := added
		if edit.Name != nil {
			forms = append(forms, e.Name)
		}
		for _, f := range forms {
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "name"}, {Name: "entity"}},
				DoUpdates: clause.Assignments(map[string]any{"weight": 1.0, "type": e.Type}),
			}).Create(&EntityName{Name: MatchKey(f, e.Type), EntityID: id, Type: e.Type, Weight: 1}).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.GetEntity(id)
}

// DeleteEntity deletes an entity, its names, topics and vector, and its
// links to articles; the articles stay.
func (s *Store) DeleteEntity(id uint) error {
	return s.write(func(tx *gorm.DB) error {
		res := tx.Delete(&Entity{}, id)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrEntityNotFound
		}
		if err := tx.Where("entity = ?", id).Delete(&ArticleEntity{}).Error; err != nil {
			return err
		}
		if err := tx.Where("entity = ?", id).Delete(&EntityName{}).Error; err != nil {
			return err
		}
		return deleteOwned(tx, KindEntity, id)
	})
}

// StoryEdit is a change to a story; nil fields are left as they are.
type StoryEdit struct {
	Title, Body *string
	Flagged     *bool
}

// UpdateStory applies edit to story id and returns it. A body written by
// hand is no longer the model's: the model and unsupported list clear.
func (s *Store) UpdateStory(id uint, edit StoryEdit) (*Story, error) {
	up := map[string]any{}
	if edit.Title != nil {
		up["title"] = strings.TrimSpace(*edit.Title)
	}
	if edit.Body != nil {
		up["body"], up["model"], up["unsupported"], up["flagged"] = strings.TrimSpace(*edit.Body), "", jsonText([]string{}), false
	}
	if edit.Flagged != nil {
		up["flagged"] = *edit.Flagged
	}
	if len(up) > 0 {
		err := s.write(func(tx *gorm.DB) error {
			res := tx.Model(&Story{}).Where("id = ?", id).Updates(up)
			if res.Error == nil && res.RowsAffected == 0 {
				return ErrStoryNotFound
			}
			return res.Error
		})
		if err != nil {
			return nil, err
		}
		if edit.Title != nil {
			s.storyMu.Lock()
			s.sidx = nil // the index matches on titles
			s.storyMu.Unlock()
		}
	}
	return s.GetStory(id)
}

// Review reasons: why an entity may be wrong and worth a look.
const (
	ReviewTwoTypes    = "two_types"    // the same name is also saved under another type
	ReviewMisc        = "misc"         // typed MISC: the recogniser was unsure
	ReviewShortPerson = "short_person" // a person known by one word, maybe a surname of someone saved in full
	ReviewOneArticle  = "one_article"  // seen in one article only
)

// checked reports whether someone corrected or confirmed e by hand.
func checked(e *Entity) bool {
	_, ok := e.Meta["checked"]
	return ok
}

// ReviewReasons returns why each entity may be wrong, for those that have
// a reason and were not checked by hand.
func (s *Store) ReviewReasons(ents []Entity) (map[uint][]string, error) {
	out := map[uint][]string{}
	keys := map[string]bool{}
	for i := range ents {
		keys[ents[i].Key] = true
	}
	two := map[string]map[string]bool{} // key -> types saved
	if len(keys) > 0 {
		list := make([]string, 0, len(keys))
		for k := range keys {
			list = append(list, k)
		}
		var rows []struct{ Key, Type string }
		for start := 0; start < len(list); start += 500 {
			var part []struct{ Key, Type string }
			if err := s.read().Model(&Entity{}).Select("key, type").Where("key IN ?", list[start:min(start+500, len(list))]).Scan(&part).Error; err != nil {
				return nil, err
			}
			rows = append(rows, part...)
		}
		for _, r := range rows {
			if two[r.Key] == nil {
				two[r.Key] = map[string]bool{}
			}
			two[r.Key][r.Type] = true
		}
	}
	for i := range ents {
		e := &ents[i]
		if checked(e) {
			continue
		}
		var why []string
		if len(two[e.Key]) > 1 {
			why = append(why, ReviewTwoTypes)
		}
		if e.Type == "MISC" {
			why = append(why, ReviewMisc)
		}
		if e.Type == "PERSON" && !strings.Contains(e.Key, " ") {
			why = append(why, ReviewShortPerson)
		}
		if e.Articles <= 1 {
			why = append(why, ReviewOneArticle)
		}
		if len(why) > 0 {
			out[e.ID] = why
		}
	}
	return out, nil
}

// EntitiesToReview returns up to limit entities most worth checking, of
// type typ if given: names saved under two types, MISC entities and
// one-word people, not yet checked by hand, most mentioned first.
func (s *Store) EntitiesToReview(typ string, limit int) ([]Entity, error) {
	if limit <= 0 {
		limit = 20
	}
	q := s.read().Model(&Entity{}).
		Where(`COALESCE(meta, '') NOT LIKE '%"checked"%'`).
		Where(`type = 'MISC' OR (type = 'PERSON' AND key NOT LIKE '% %') OR key IN (SELECT key FROM entities GROUP BY key HAVING COUNT(DISTINCT type) > 1)`)
	if typ != "" {
		q = q.Where("type = ?", typ)
	}
	var out []Entity
	return out, q.Order("articles DESC, id").Limit(limit).Find(&out).Error
}
