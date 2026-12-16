// SPDX-License-Identifier: MIT

package store

import (
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Model is a trained model the service keeps between runs.
type Model struct {
	Name      string `gorm:"primaryKey"`
	Data      []byte
	Examples  int64 // outcomes it learned from
	UpdatedAt time.Time
}

// LoadModel returns a saved model's data, or nil if there is none.
func (s *Store) LoadModel(name string) ([]byte, error) {
	var m Model
	err := s.db.First(&m, "name = ?", name).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return m.Data, err
}

// SaveModel stores a model's data, replacing the last.
func (s *Store) SaveModel(name string, data []byte, examples int64) error {
	return s.db.Clauses(clause.OnConflict{UpdateAll: true}).Create(&Model{Name: name, Data: data, Examples: examples, UpdatedAt: time.Now()}).Error
}
