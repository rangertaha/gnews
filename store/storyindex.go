// SPDX-License-Identifier: MIT

package store

import (
	"slices"
	"time"
)

// storyIndex keeps the recent stories' source titles in memory, so an
// article finds its story without a query: each title's words, and for
// each word the stories using it. AssignStory keeps it current; any other
// change to stories drops it and the next assignment reads it again.
// s.storyMu guards it.
type storyIndex struct {
	since   time.Time // holds every story active since this time
	stories map[uint]*indexedStory
	words   map[string]map[uint]struct{}
}

type indexedStory struct {
	first, last time.Time
	members     map[uint]map[string]bool // article -> its title's words
}

// indexSpan is how far back the index reaches: twice the window, so an
// article published up to a window ago is matched from memory.
const indexSpan = 2 * storyWindow

// storyIndexFor returns the index, reading it when it is missing or too
// old for an article at `at`; nil when `at` lies before what it can cover.
func (s *Store) storyIndexFor(at, now time.Time) (*storyIndex, error) {
	if at.Before(now.Add(-storyWindow)) {
		return nil, nil // a backfilled article: its day is not in memory
	}
	if s.sidx != nil && !at.Add(-storyWindow).Before(s.sidx.since) {
		return s.sidx, nil
	}
	since := now.Add(-indexSpan)
	var rows []struct {
		StoryID     uint
		ArticleID   uint
		Title       string
		First, Last time.Time
	}
	err := s.db.Table("members").Select("members.story AS story_id, members.article AS article_id, members.title, stories.first, stories.last").
		Joins("JOIN stories ON stories.id = members.story").
		Where("stories.last >= ?", since.UTC()).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	idx := &storyIndex{since: since, stories: map[uint]*indexedStory{}, words: map[string]map[uint]struct{}{}}
	for _, r := range rows {
		idx.add(r.StoryID, r.ArticleID, r.Title, r.First, r.Last)
	}
	s.sidx = idx
	return idx, nil
}

// add records an article's title in its story, widening the story's
// first and last dates to take in first and last.
func (idx *storyIndex) add(story, article uint, title string, first, last time.Time) {
	st := idx.stories[story]
	if st == nil {
		st = &indexedStory{members: map[uint]map[string]bool{}, first: first, last: last}
		idx.stories[story] = st
	}
	if first.Before(st.first) {
		st.first = first
	}
	if last.After(st.last) {
		st.last = last
	}
	words := titleWords(title)
	st.members[article] = words
	for w := range words {
		set := idx.words[w]
		if set == nil {
			set = map[uint]struct{}{}
			idx.words[w] = set
		}
		set[story] = struct{}{}
	}
}

// best is the story whose source title is most like words among those
// active within the window of at, scoring at least sameTitle; 0 for none.
// As the query it replaces, a tie goes to the most recently active story.
func (idx *storyIndex) best(words map[string]bool, at time.Time) uint {
	cands := map[uint]struct{}{}
	for w := range words {
		for id := range idx.words[w] {
			cands[id] = struct{}{}
		}
	}
	lo, hi := at.Add(-storyWindow), at.Add(storyWindow)
	ids := make([]uint, 0, len(cands))
	for id := range cands {
		st := idx.stories[id]
		if st != nil && !st.last.Before(lo) && !st.first.After(hi) {
			ids = append(ids, id)
		}
	}
	slices.SortFunc(ids, func(a, b uint) int {
		if c := idx.stories[b].last.Compare(idx.stories[a].last); c != 0 {
			return c
		}
		return int(b) - int(a)
	})
	var id uint
	bestScore := sameTitle
	for _, c := range ids {
		for _, mw := range idx.stories[c].members {
			if sc := jaccard(words, mw); sc > bestScore || (id == 0 && sc >= bestScore) {
				id, bestScore = c, sc
			}
		}
	}
	return id
}
