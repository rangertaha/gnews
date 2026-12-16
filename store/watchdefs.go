// SPDX-License-Identifier: MIT

package store

import (
	"errors"
	"time"

	"gorm.io/gorm"
)

// WatchDef is a watch a client added: what a user wants followed. The
// service matches saved articles against it, steers crawling toward it and
// notifies its matches, like the watches in its configuration file.
type WatchDef struct {
	ID       uint     `gorm:"primaryKey" json:"id"`
	Name     string   `gorm:"uniqueIndex;not null" json:"name"`
	Keywords []string `gorm:"serializer:json" json:"keywords,omitempty"`
	Regex    string   `json:"regex,omitempty"`
	// Topics are IPTC Media Topic codes, e.g. "20000763".
	Topics []string `gorm:"serializer:json" json:"topics,omitempty"`
	// Entities are named entities, "Name" or "TYPE:Name" (PERSON, ORG,
	// LOCATION, EVENT, MISC).
	Entities  []string  `gorm:"serializer:json" json:"entities,omitempty"`
	In        []string  `gorm:"serializer:json" json:"in,omitempty"`
	Sites     []string  `gorm:"serializer:json" json:"sites,omitempty"`
	Notify    bool      `json:"notify"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ListWatchDefs returns the watches clients added, by name.
func (s *Store) ListWatchDefs() ([]WatchDef, error) {
	var out []WatchDef
	return out, s.db.Order("name").Find(&out).Error
}

// GetWatchDef returns a client's watch by name.
func (s *Store) GetWatchDef(name string) (*WatchDef, error) {
	var w WatchDef
	err := s.db.Where("name = ?", name).First(&w).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return &w, err
}

// SaveWatchDef adds a watch, or replaces the one with its name.
func (s *Store) SaveWatchDef(w *WatchDef) error {
	if old, err := s.GetWatchDef(w.Name); err == nil {
		w.ID, w.CreatedAt = old.ID, old.CreatedAt
	} else if !errors.Is(err, ErrNotFound) {
		return err
	}
	return s.db.Save(w).Error
}

// DeleteWatchDef removes a client's watch; its recorded matches stay.
func (s *Store) DeleteWatchDef(name string) error {
	res := s.db.Where("name = ?", name).Delete(&WatchDef{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}
