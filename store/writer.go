// SPDX-License-Identifier: MIT

package store

import (
	"errors"
	"fmt"

	"gorm.io/gorm"
)

// maxGroup is the most small writes one transaction commits together.
const maxGroup = 256

// errClosed is returned by a write after the store closed.
var errClosed = errors.New("store: closed")

// writeReq is one small write waiting for the writer.
type writeReq struct {
	fn   func(tx *gorm.DB) error
	done chan error
}

// write runs fn in a transaction it shares with the other writes waiting
// at the same time (group commit): the database has one write connection,
// and with every probe, feed and failure record its own transaction,
// hundreds of goroutines queued for it and article saves waited behind
// them. Each fn runs in its own savepoint, so its error undoes only its own
// changes and comes back to its caller. fn must use tx only, never the
// store's own handles.
func (s *Store) write(fn func(tx *gorm.DB) error) error {
	req := writeReq{fn: fn, done: make(chan error, 1)}
	select {
	case s.wq <- req:
		return <-req.done
	case <-s.wstop:
		return errClosed
	}
}

// writer commits the waiting writes, a group at a time, until the store
// closes; the writes waiting then are committed before it returns.
func (s *Store) writer() {
	defer close(s.wdone)
	for {
		var first writeReq
		select {
		case first = <-s.wq:
		case <-s.wstop:
			for {
				select {
				case r := <-s.wq:
					s.commit([]writeReq{r})
				default:
					return
				}
			}
		}
		group := []writeReq{first}
	more:
		for len(group) < maxGroup {
			select {
			case r := <-s.wq:
				group = append(group, r)
			default:
				break more
			}
		}
		s.commit(group)
	}
}

// commit runs a group of writes in one transaction and tells each caller
// how its own write went.
func (s *Store) commit(group []writeReq) {
	errs := make([]error, len(group))
	err := s.db.Transaction(func(tx *gorm.DB) error {
		for i, r := range group {
			if err := tx.Exec("SAVEPOINT w").Error; err != nil {
				return err
			}
			if errs[i] = run(r.fn, tx); errs[i] != nil {
				if err := tx.Exec("ROLLBACK TO w").Error; err != nil {
					return err
				}
			}
			if err := tx.Exec("RELEASE w").Error; err != nil {
				return err
			}
		}
		return nil
	})
	for i, r := range group {
		if err != nil && errs[i] == nil {
			errs[i] = err
		}
		r.done <- errs[i]
	}
}

// run calls fn, turning a panic into its error so one bad write cannot
// stop the writer.
func run(fn func(tx *gorm.DB) error, tx *gorm.DB) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("store: write panicked: %v", p)
		}
	}()
	return fn(tx)
}
