// SPDX-License-Identifier: MIT

package service

import (
	"errors"
	"fmt"
	"slices"

	"github.com/rangertaha/newspaper/store"
)

// The watches in force are the configuration file's and those clients
// added, kept in the database. A change from a client takes effect at
// once: matching, crawl priority, the link model and site ranking all read
// watchList.

// ErrWatchFromConfig is returned for a change to a watch defined in the
// configuration file: edit the file instead.
var ErrWatchFromConfig = errors.New("watch is defined in the configuration file")

// watchList returns the watches in force. The slice is not changed after
// it is published, so callers may keep it.
func (s *Service) watchList() []Watch {
	s.watchMu.RLock()
	defer s.watchMu.RUnlock()
	return s.watches
}

// loadWatches rebuilds the watches in force from the configuration file's
// and the database's. A stored watch that no longer compiles is skipped
// and logged.
func (s *Service) loadWatches() error {
	defs, err := s.store.ListWatchDefs()
	if err != nil {
		return err
	}
	list := make([]Watch, 0, len(s.conf().Watches)+len(defs))
	for _, w := range s.conf().Watches {
		w.Origin = "config"
		list = append(list, w)
	}
	for _, d := range defs {
		if slices.ContainsFunc(list, func(w Watch) bool { return w.Name == d.Name }) {
			s.log.Warn("watch shadowed by the configuration file's", "watch", d.Name)
			continue
		}
		w := watchFromDef(d)
		if err := w.compile(); err != nil {
			s.log.Warn("stored watch skipped", "watch", d.Name, "err", err)
			continue
		}
		list = append(list, w)
	}
	s.watchMu.Lock()
	s.watches = list
	s.watchMu.Unlock()
	return nil
}

func watchFromDef(d store.WatchDef) Watch {
	notify := d.Notify
	return Watch{Name: d.Name, Keywords: d.Keywords, Regex: d.Regex, Topics: d.Topics, Entities: d.Entities,
		In: d.In, Sites: d.Sites, Notify: &notify, Origin: "client"}
}

// ErrWatchExists is returned when adding a watch whose name is taken.
var ErrWatchExists = errors.New("a watch with this name exists")

// AddWatch adds a watch; ErrWatchExists if its name is taken.
func (s *Service) AddWatch(w Watch) (*Watch, error) {
	if s.watch(w.Name) != nil {
		return nil, fmt.Errorf("%w: %s", ErrWatchExists, w.Name)
	}
	return s.saveWatch(w)
}

// UpdateWatch replaces a watch a client added; store.ErrNotFound if there
// is none by its name.
func (s *Service) UpdateWatch(w Watch) (*Watch, error) {
	if slices.ContainsFunc(s.conf().Watches, func(c Watch) bool { return c.Name == w.Name }) {
		return nil, fmt.Errorf("%w: %s", ErrWatchFromConfig, w.Name)
	}
	if _, err := s.store.GetWatchDef(w.Name); err != nil {
		return nil, err
	}
	return s.saveWatch(w)
}

// saveWatch checks w (ErrInvalidRequest says what is wrong), stores it and
// puts it in force.
func (s *Service) saveWatch(w Watch) (*Watch, error) {
	if slices.ContainsFunc(s.conf().Watches, func(c Watch) bool { return c.Name == w.Name }) {
		return nil, fmt.Errorf("%w: %s", ErrWatchFromConfig, w.Name)
	}
	if w.Notify == nil {
		t := true
		w.Notify = &t
	}
	if err := w.compile(); err != nil {
		return nil, fmt.Errorf("%w: watch %s: %w", ErrInvalidRequest, w.Name, err)
	}
	d := store.WatchDef{Name: w.Name, Keywords: w.Keywords, Regex: w.Regex, Topics: w.Topics, Entities: w.Entities,
		In: w.In, Sites: w.Sites, Notify: *w.Notify}
	if err := s.store.SaveWatchDef(&d); err != nil {
		return nil, err
	}
	if err := s.loadWatches(); err != nil {
		return nil, err
	}
	s.log.Info("watch saved", "watch", w.Name)
	return s.watch(w.Name), nil
}

// DeleteWatch removes a client's watch; its recorded matches stay.
func (s *Service) DeleteWatch(name string) error {
	if slices.ContainsFunc(s.conf().Watches, func(c Watch) bool { return c.Name == name }) {
		return fmt.Errorf("%w: %s", ErrWatchFromConfig, name)
	}
	if err := s.store.DeleteWatchDef(name); err != nil {
		return err
	}
	s.log.Info("watch removed", "watch", name)
	return s.loadWatches()
}
