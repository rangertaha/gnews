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
	Examples  int64  // outcomes it learned from
	Meta      string // JSON the model's owner keeps with it
	UpdatedAt time.Time
}

// LoadModel returns a saved model's data, or nil if there is none.
func (s *Store) LoadModel(name string) ([]byte, error) {
	m, err := s.GetModel(name)
	if m == nil {
		return nil, err
	}
	return m.Data, err
}

// GetModel returns a saved model, or nil if there is none.
func (s *Store) GetModel(name string) (*Model, error) {
	var m Model
	err := s.db.First(&m, "name = ?", name).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// SaveModel stores a model's data, replacing the last.
func (s *Store) SaveModel(name string, data []byte, examples int64) error {
	return s.SaveModelMeta(name, data, examples, "")
}

// SaveModelMeta stores a model's data with its owner's metadata.
func (s *Store) SaveModelMeta(name string, data []byte, examples int64, meta string) error {
	return s.db.Clauses(clause.OnConflict{UpdateAll: true}).Create(&Model{Name: name, Data: data, Examples: examples,
		Meta: meta, UpdatedAt: time.Now()}).Error
}
