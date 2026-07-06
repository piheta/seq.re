package tasks

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/dgraph-io/badger/v4"
)

var ErrVersionConflict = errors.New("version conflict")

type TaskListRepo struct {
	db *badger.DB
}

func NewTaskListRepo(db *badger.DB) *TaskListRepo {
	return &TaskListRepo{db: db}
}

func (r *TaskListRepo) Create(list *TaskList) error {
	return r.db.Update(func(txn *badger.Txn) error {
		data, _ := json.Marshal(list)
		entry := badger.NewEntry([]byte(list.ID), data).WithTTL(time.Until(list.ExpiresAt))
		return txn.SetEntry(entry)
	})
}

func (r *TaskListRepo) GetByID(id string) (*TaskList, error) {
	var list TaskList

	err := r.db.View(func(txn *badger.Txn) error {
		item, err := txn.Get([]byte(id))
		if err != nil {
			return err
		}

		return item.Value(func(val []byte) error {
			return json.Unmarshal(val, &list)
		})
	})

	if err != nil {
		return nil, err
	}

	return &list, nil
}

// SaveWithVersion replaces the list data if expectedVersion matches the stored
// version, bumping the version and refreshing the TTL. Encryption fields are
// always carried over from the stored record. Returns ErrVersionConflict when
// another device saved first.
func (r *TaskListRepo) SaveWithVersion(id string, expectedVersion int, newData string, newExpiresAt time.Time) (*TaskList, error) {
	var list TaskList

	err := r.db.Update(func(txn *badger.Txn) error {
		item, err := txn.Get([]byte(id))
		if err != nil {
			return err
		}

		if err := item.Value(func(val []byte) error {
			return json.Unmarshal(val, &list)
		}); err != nil {
			return err
		}

		if list.Version != expectedVersion {
			return ErrVersionConflict
		}

		list.Data = newData
		list.Version++
		list.UpdatedAt = time.Now()
		list.ExpiresAt = newExpiresAt

		data, _ := json.Marshal(list)
		entry := badger.NewEntry([]byte(id), data).WithTTL(time.Until(newExpiresAt))
		return txn.SetEntry(entry)
	})

	if err != nil {
		return nil, err
	}

	return &list, nil
}

func (r *TaskListRepo) CountTaskLists() (encrypted, unencrypted int, err error) {
	return encrypted, unencrypted, r.db.View(func(txn *badger.Txn) error {
		opts := badger.DefaultIteratorOptions
		opts.PrefetchValues = true
		it := txn.NewIterator(opts)
		defer it.Close()

		for it.Rewind(); it.Valid(); it.Next() {
			item := it.Item()

			if len(item.Key()) != IDLength {
				continue
			}

			_ = item.Value(func(val []byte) error {
				var list TaskList
				if err := json.Unmarshal(val, &list); err != nil || list.Data == "" {
					return err
				}

				if list.Encrypted {
					encrypted++
				} else {
					unencrypted++
				}
				return nil
			})
		}
		return nil
	})
}
