// SPDX-License-Identifier: MIT

package store

import (
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// An entity's vector is the running mean of the embeddings of the articles
// that mention it: where it sits in what the news is about. Its topics are
// the IPTC topics closest to that vector. Both live in the shared vectors
// and topics tables, kind "entity".

// addToEntityVectors folds an article's embedding into the vectors of the
// entities it mentions and marks their topics stale.
func addToEntityVectors(tx *gorm.DB, articleID uint, model string, v []float32, now time.Time) error {
	var ids []uint
	if err := tx.Model(&ArticleEntity{}).Where("article = ?", articleID).Pluck("entity", &ids).Error; err != nil {
		return err
	}
	for _, id := range ids {
		var ev Vector
		if err := tx.Where("kind = ? AND owner = ? AND code = '' AND model = ?", KindEntity, id, model).Limit(1).Find(&ev).Error; err != nil {
			return err
		}
		mean, n := v, 1
		if ev.Owner != 0 {
			if old := DecodeVector(ev.Vector); len(old) == len(v) {
				n = ev.Count + 1
				mean = make([]float32, len(v))
				for i := range v {
					mean[i] = old[i] + (v[i]-old[i])/float32(n)
				}
			}
		}
		if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&Vector{
			Kind: KindEntity, Owner: id, Model: model, Vector: EncodeVector(mean), Count: n, UpdatedAt: now.UTC(),
		}).Error; err != nil {
			return err
		}
	}
	return nil
}

// EntityVectors returns the vectors under model of the given entities.
func (s *Store) EntityVectors(model string, ids []uint) (map[uint][]float32, error) {
	var rows []Vector
	err := s.db.Where("kind = ? AND model = ? AND owner IN ?", KindEntity, model, ids).Find(&rows).Error
	out := make(map[uint][]float32, len(rows))
	for _, r := range rows {
		out[r.Owner] = DecodeVector(r.Vector)
	}
	return out, err
}

// UntaggedEntities returns up to limit entity vectors under model that
// changed since their topics were set, most-mentioned entities first.
func (s *Store) UntaggedEntities(model string, limit int) (map[uint][]float32, error) {
	var rows []Vector
	err := s.db.Joins("JOIN entities ON entities.id = vectors.owner").
		Where("vectors.kind = ? AND vectors.model = ? AND NOT vectors.tagged", KindEntity, model).
		Order("entities.articles DESC").Limit(limit).Find(&rows).Error
	out := make(map[uint][]float32, len(rows))
	for _, r := range rows {
		out[r.Owner] = DecodeVector(r.Vector)
	}
	return out, err
}

// EntityTopic is one of the IPTC Media Topics an entity is about.
type EntityTopic struct {
	EntityID uint    `json:"entity_id"`
	Code     string  `json:"code"`
	Rank     int     `json:"rank"`  // 1 is the closest
	Score    float32 `json:"score"` // cosine similarity of the entity's vector and the topic
}

// TagEntity replaces an entity's topics with tags, ranked in the order
// given, and marks its vector under model as tagged.
func (s *Store) TagEntity(entityID uint, model string, tags []EntityTopic) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("kind = ? AND owner = ?", KindEntity, entityID).Delete(&Topic{}).Error; err != nil {
			return err
		}
		now := time.Now().UTC()
		for i := range tags {
			tags[i].EntityID, tags[i].Rank = entityID, i+1
			if err := tx.Create(&Topic{Kind: KindEntity, Owner: entityID, Code: tags[i].Code, Rank: i + 1,
				Score: tags[i].Score, Model: model, TaggedAt: now}).Error; err != nil {
				return err
			}
		}
		return tx.Model(&Vector{}).Where("kind = ? AND owner = ? AND model = ?", KindEntity, entityID, model).
			Update("tagged", true).Error
	})
}

// EntityTopics returns an entity's topics, closest first.
func (s *Store) EntityTopics(entityID uint) ([]EntityTopic, error) {
	var rows []Topic
	err := s.db.Where("kind = ? AND owner = ?", KindEntity, entityID).Order("rank").Find(&rows).Error
	out := make([]EntityTopic, len(rows))
	for i, r := range rows {
		out[i] = EntityTopic{EntityID: r.Owner, Code: r.Code, Rank: r.Rank, Score: r.Score}
	}
	return out, err
}

// ReconcileEntities merges short-form entities into the full name they are
// (step 5 of resolution): a one-word person, or an organisation whose key
// is 2–6 letters, with a vector over mergeMinCount articles, is merged into
// the one same-type entity it is a short form of whose vector is within
// mergeMinCosine and closer than any other by mergeMinLead. It looks at up
// to limit entities and returns the merges, dropped id to kept id.
func (s *Store) ReconcileEntities(model string, limit int) (map[uint]uint, error) {
	merged, _, err := s.reconcile(model, false, time.Time{}, 0, limit)
	return merged, err
}

// ReconcileEntitiesAfter is ReconcileEntities over the next limit short
// names with ids above after, in id order, and returns the last id looked
// at (0 once past the end, to start again). Called in turn it reaches every
// short name, where the best known first would look at the same ones each
// time, most of them with no full name to merge into.
func (s *Store) ReconcileEntitiesAfter(model string, after uint, limit int) (map[uint]uint, uint, error) {
	return s.reconcile(model, true, time.Time{}, after, limit)
}

// ReconcileEntitiesSince is ReconcileEntitiesAfter over only the short
// names that may have changed since a time: those seen since, and those
// that are the last word of a name first seen since. A short name looked
// at before, with no full name to join, stays that way until one of
// these happens; looking at every one each pass took minutes at hundreds
// of thousands of entities, for a few merges. The zero time looks at all.
func (s *Store) ReconcileEntitiesSince(model string, since time.Time, after uint, limit int) (map[uint]uint, uint, error) {
	return s.reconcile(model, true, since, after, limit)
}

// reconcile merges short names: the best known first, or, inTurn, those
// with ids above after, in id order.
func (s *Store) reconcile(model string, inTurn bool, since time.Time, after uint, limit int) (map[uint]uint, uint, error) {
	// Short names: one word, a person's surname or an acronym. Those
	// without a vector are merged only when a single full name fits.
	var shorts []Entity
	q := s.db.Where(`((entities.type IN ('PERSON', 'MISC') AND entities.key NOT LIKE '% %')
			OR (entities.type = 'ORG' AND entities.key NOT LIKE '% %' AND length(entities.key) BETWEEN 2 AND 6))`)
	if !inTurn {
		q = q.Order("entities.articles DESC")
	} else {
		q = q.Where("entities.id > ?", after).Order("entities.id")
	}
	if !since.IsZero() {
		at := UTCTime{since}
		q = q.Where(`entities.last >= ? OR entities.key IN (SELECT names.name FROM names
			JOIN entities AS full ON full.id = names.entity
			WHERE full.first >= ? AND names.name NOT LIKE '% %')`, at, at)
	}
	if err := q.Limit(limit).Find(&shorts).Error; err != nil {
		return nil, 0, err
	}
	var last uint
	if inTurn && len(shorts) == limit {
		last = shorts[len(shorts)-1].ID
	}
	merged, err := s.mergeShorts(model, shorts)
	return merged, last, err
}

// mergeShorts merges each short name into the full name it is, if one
// fits.
func (s *Store) mergeShorts(model string, shorts []Entity) (map[uint]uint, error) {
	merged := map[uint]uint{}
	for _, sh := range shorts {
		key := MatchKey(sh.Name, sh.Type)
		var cands []EntityName
		types := []string{sh.Type}
		if sh.Type == "MISC" { // a lone surname the recogniser could not type
			types = []string{"MISC", "PERSON"}
		}
		if err := s.db.Where("name = ? AND entity <> ? AND type IN ?", key, sh.ID, types).Find(&cands).Error; err != nil {
			return merged, err
		}
		var ids []uint
		for _, c := range cands {
			if _, gone := merged[c.EntityID]; !gone {
				ids = append(ids, c.EntityID)
			}
		}
		if len(ids) == 0 {
			continue
		}
		var full []Entity
		if err := s.db.Where("id IN ?", ids).Find(&full).Error; err != nil {
			return merged, err
		}
		ids = ids[:0]
		for _, f := range full {
			if shortFor(key, MatchKey(f.Name, f.Type), f.Type) {
				ids = append(ids, f.ID)
			}
		}
		if len(ids) == 0 {
			continue
		}
		if len(ids) == 1 {
			// One full name fits: merge into it when it is the better known.
			for _, f := range full {
				if f.ID == ids[0] && f.Articles >= sh.Articles && f.Type != "MISC" {
					if err := s.MergeEntities(f.ID, sh.ID); err == nil {
						merged[sh.ID] = f.ID
					} else if !errors.Is(err, ErrDifferentEntities) {
						return merged, err
					}
				}
			}
			if _, done := merged[sh.ID]; done {
				continue
			}
		}
		vecs, err := s.EntityVectors(model, append(ids, sh.ID))
		if err != nil {
			return merged, err
		}
		self := vecs[sh.ID]
		if len(self) == 0 {
			continue
		}
		best, second, bestID := -1.0, -1.0, uint(0)
		for _, id := range ids {
			v, ok := vecs[id]
			if !ok {
				continue
			}
			if sim := cosine(self, v); sim > best {
				best, second, bestID = sim, best, id
			} else if sim > second {
				second = sim
			}
		}
		if bestID == 0 || best < mergeMinCosine || best-second < mergeMinLead {
			continue
		}
		switch err := s.MergeEntities(bestID, sh.ID); {
		case err == nil:
			merged[sh.ID] = bestID
		case errors.Is(err, ErrDifferentEntities):
		default:
			return merged, err
		}
	}
	return merged, nil
}
