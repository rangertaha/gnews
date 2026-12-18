// SPDX-License-Identifier: MIT

package store

// EntityStats are counts over the entities table, for metrics.
type EntityStats struct {
	ByType     map[string]int // entities of each type
	Linked     int            // entities with a Wikidata id
	CrossType  int            // names stored under more than one type
	SplitNames int            // lone surnames beside a full name they may be
	Mentions   int            // article-entity links
}

// EntityStats counts the entities: by type, linked to Wikidata, the same
// name under two types, and lone surnames a full person's name also has
// (the duplicates resolution should have merged).
func (s *Store) EntityStats() (EntityStats, error) {
	st := EntityStats{ByType: map[string]int{}}
	db := s.read()
	var rows []struct {
		Type string
		N    int
	}
	if err := db.Raw(`SELECT type, COUNT(*) AS n FROM entities GROUP BY type`).Scan(&rows).Error; err != nil {
		return st, err
	}
	for _, r := range rows {
		st.ByType[r.Type] = r.N
	}
	for _, q := range []struct {
		dst *int
		sql string
	}{
		{&st.Linked, `SELECT COUNT(*) FROM entities WHERE meta LIKE '%"wikidata"%'`},
		{&st.CrossType, `SELECT COUNT(*) FROM (SELECT key FROM entities GROUP BY key HAVING COUNT(*) > 1)`},
		{&st.SplitNames, `SELECT COUNT(DISTINCT s.id) FROM entities s
			JOIN names n ON n.name = s.key AND n.entity <> s.id AND n.type = 'PERSON'
			JOIN entities f ON f.id = n.entity AND f.key LIKE '% %'
			WHERE s.type IN ('PERSON', 'MISC') AND s.key NOT LIKE '% %'`},
		{&st.Mentions, `SELECT COUNT(*) FROM mentions`},
	} {
		if err := db.Raw(q.sql).Scan(q.dst).Error; err != nil {
			return st, err
		}
	}
	return st, nil
}
