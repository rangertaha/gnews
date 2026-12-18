// SPDX-License-Identifier: MIT

package store

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"time"

	"gorm.io/gorm"
)

// TrainingPage is a page kept for training the body model: its HTML, and,
// once someone labels it, its article text.
type TrainingPage struct {
	ID        uint   `gorm:"primaryKey"`
	URL       string `gorm:"uniqueIndex"`
	Language  string
	Reason    string // why it was kept: sample, disagree, not_article
	HTMLGzip  []byte // the page, gzipped
	Extracted string // the text the extractor gave when it was kept
	// Label is the article text a labeller chose; NotArticle says the page
	// has none. Unlabelled pages have neither.
	Label      string
	NotArticle bool
	LabeledBy  string
	LabeledAt  *time.Time
	CreatedAt  time.Time
}

// Labeled reports whether the page has been labelled.
func (p *TrainingPage) Labeled() bool { return p.LabeledAt != nil }

// HTML returns the page's HTML.
func (p *TrainingPage) HTML() (string, error) {
	r, err := gzip.NewReader(bytes.NewReader(p.HTMLGzip))
	if err != nil {
		return "", err
	}
	b, err := io.ReadAll(r)
	return string(b), err
}

// ErrTrainingFull says the store already keeps as many unlabelled pages as
// it may.
var ErrTrainingFull = errors.New("store: enough unlabelled training pages")

// KeepTrainingPage keeps a page for labelling unless it is kept already or
// maxUnlabeled unlabelled pages are waiting (then ErrTrainingFull).
func (s *Store) KeepTrainingPage(url, lang, reason, html, extracted string, maxUnlabeled int) error {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	if _, err := w.Write([]byte(html)); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	p := TrainingPage{URL: url, Language: lang, Reason: reason, HTMLGzip: b.Bytes(), Extracted: extracted}
	return s.write(func(tx *gorm.DB) error {
		var waiting int64
		if err := tx.Model(&TrainingPage{}).Where("labeled IS NULL").Count(&waiting).Error; err != nil {
			return err
		}
		if int(waiting) >= maxUnlabeled {
			return ErrTrainingFull
		}
		return tx.Where(TrainingPage{URL: url}).FirstOrCreate(&p).Error
	})
}

func gzipText(text string) ([]byte, error) {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	if _, err := w.Write([]byte(text)); err != nil {
		return nil, err
	}
	err := w.Close()
	return b.Bytes(), err
}

// KeepLabeledPage keeps a page that comes with its label (one labelled
// automatically), unless it is kept already or max pages were kept for the
// same reason (then ErrTrainingFull).
func (s *Store) KeepLabeledPage(url, lang, reason, html, label, by string, at time.Time, max int) error {
	z, err := gzipText(html)
	if err != nil {
		return err
	}
	p := TrainingPage{URL: url, Language: lang, Reason: reason, HTMLGzip: z, Label: label, LabeledBy: by, LabeledAt: &at}
	return s.write(func(tx *gorm.DB) error {
		var n int64
		if err := tx.Model(&TrainingPage{}).Where("reason = ?", reason).Count(&n).Error; err != nil {
			return err
		}
		if int(n) >= max {
			return ErrTrainingFull
		}
		return tx.Where(TrainingPage{URL: url}).FirstOrCreate(&p).Error
	})
}

// TrainingPages lists kept pages, oldest first: labelled ones or unlabelled
// ones.
func (s *Store) TrainingPages(labeled bool, limit int) ([]TrainingPage, error) {
	q := s.db.Order("id")
	if labeled {
		q = q.Where("labeled IS NOT NULL")
	} else {
		q = q.Where("labeled IS NULL")
	}
	if limit > 0 {
		q = q.Limit(limit)
	}
	var out []TrainingPage
	return out, q.Find(&out).Error
}

// GetTrainingPage returns one kept page.
func (s *Store) GetTrainingPage(id uint) (*TrainingPage, error) {
	var p TrainingPage
	err := s.db.First(&p, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return &p, err
}

// LabelTrainingPage records a page's article text, or that it has none.
func (s *Store) LabelTrainingPage(id uint, text string, notArticle bool, by string, at time.Time) error {
	res := s.db.Model(&TrainingPage{}).Where("id = ?", id).Updates(map[string]any{
		"label": text, "rejected": notArticle, "labeler": by, "labeled": at})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// TrainingCounts returns how many kept pages are labelled and unlabelled.
func (s *Store) TrainingCounts() (labeled, unlabeled int64, err error) {
	if err = s.db.Model(&TrainingPage{}).Where("labeled IS NOT NULL").Count(&labeled).Error; err != nil {
		return
	}
	err = s.db.Model(&TrainingPage{}).Where("labeled IS NULL").Count(&unlabeled).Error
	return
}
