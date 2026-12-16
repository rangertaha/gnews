// SPDX-License-Identifier: MIT

package store

import (
	"time"

	"gorm.io/gorm/clause"
)

// ConfigOverride is one setting a client changed on a running server: a
// dotted path into the service configuration ("politeness.delay") and its
// YAML value ("2s"). Overrides are applied on top of the configuration
// file, which keeps the defaults.
type ConfigOverride struct {
	Path      string    `gorm:"primaryKey" json:"path"`
	Value     string    `gorm:"not null" json:"value"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ConfigOverrides returns the overrides, by path.
func (s *Store) ConfigOverrides() ([]ConfigOverride, error) {
	var out []ConfigOverride
	return out, s.db.Order("path").Find(&out).Error
}

// SetConfigOverrides adds or replaces overrides and removes those in reset,
// together.
func (s *Store) SetConfigOverrides(set []ConfigOverride, reset []string) error {
	tx := s.db.Begin()
	if len(reset) > 0 {
		if err := tx.Where("path IN ?", reset).Delete(&ConfigOverride{}).Error; err != nil {
			tx.Rollback()
			return err
		}
	}
	if len(set) > 0 {
		if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&set).Error; err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit().Error
}
