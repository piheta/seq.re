package tests

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	badger "github.com/dgraph-io/badger/v4"
	"github.com/piheta/seq.re/internal/features/tasks"
	"github.com/piheta/seq.re/internal/shared"
)

func TestTaskListCreation(t *testing.T) {
	db := SetupTestDB(t)
	repo := tasks.NewTaskListRepo(db)
	service := tasks.NewTaskListService(repo)

	data := `{"schema":1,"name":"","updatedAt":0,"tasks":[]}`

	created, err := service.CreateTaskList(data, false, "", 0)
	if err != nil {
		t.Fatalf("failed to create task list: %v", err)
	}

	if len(created.ID) != tasks.IDLength {
		t.Errorf("expected id length %d, got %d", tasks.IDLength, len(created.ID))
	}

	const chars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_"
	for _, c := range created.ID {
		if !strings.ContainsRune(chars, c) {
			t.Errorf("id contains unexpected character %q", c)
		}
	}

	if created.Data != data {
		t.Errorf("expected data %s, got %s", data, created.Data)
	}

	if created.Version != 1 {
		t.Errorf("expected version 1, got %d", created.Version)
	}

	if created.CreatedAt.IsZero() || created.UpdatedAt.IsZero() {
		t.Error("expected timestamps to be set")
	}

	expectedExpiry := time.Now().Add(tasks.TaskListTTL)
	if diff := created.ExpiresAt.Sub(expectedExpiry).Abs(); diff > time.Second {
		t.Errorf("expected expiry ~90 days from now, got %v", created.ExpiresAt)
	}
}

func TestTaskListCreateEncrypted(t *testing.T) {
	db := SetupTestDB(t)
	repo := tasks.NewTaskListRepo(db)
	service := tasks.NewTaskListService(repo)

	created, err := service.CreateTaskList("ciphertext", true, "c2FsdHNhbHRzYWx0c2FsdA", 600000)
	if err != nil {
		t.Fatalf("failed to create encrypted task list: %v", err)
	}

	fetched, err := service.GetTaskList(created.ID)
	if err != nil {
		t.Fatalf("failed to fetch task list: %v", err)
	}

	if !fetched.Encrypted {
		t.Error("expected list to be encrypted")
	}
	if fetched.Salt != "c2FsdHNhbHRzYWx0c2FsdA" {
		t.Errorf("expected salt to be persisted, got %s", fetched.Salt)
	}
	if fetched.KDFIterations != 600000 {
		t.Errorf("expected 600000 kdf iterations, got %d", fetched.KDFIterations)
	}
}

func TestTaskListGetNotFound(t *testing.T) {
	db := SetupTestDB(t)
	repo := tasks.NewTaskListRepo(db)
	service := tasks.NewTaskListService(repo)

	_, err := service.GetTaskList(shared.CreateID(tasks.IDLength))
	if !errors.Is(err, badger.ErrKeyNotFound) {
		t.Errorf("expected ErrKeyNotFound, got %v", err)
	}
}

func TestTaskListSaveHappyPath(t *testing.T) {
	db := SetupTestDB(t)
	repo := tasks.NewTaskListRepo(db)
	service := tasks.NewTaskListService(repo)

	created, err := service.CreateTaskList("v1-data", false, "", 0)
	if err != nil {
		t.Fatalf("failed to create task list: %v", err)
	}

	saved, err := service.SaveTaskList(created.ID, 1, "v2-data")
	if err != nil {
		t.Fatalf("failed to save task list: %v", err)
	}

	if saved.Version != 2 {
		t.Errorf("expected version 2, got %d", saved.Version)
	}
	if saved.Data != "v2-data" {
		t.Errorf("expected new data, got %s", saved.Data)
	}
	if !saved.UpdatedAt.After(created.UpdatedAt) && !saved.UpdatedAt.Equal(created.UpdatedAt) {
		t.Error("expected UpdatedAt to advance")
	}

	fetched, err := service.GetTaskList(created.ID)
	if err != nil {
		t.Fatalf("failed to fetch task list: %v", err)
	}
	if fetched.Data != "v2-data" || fetched.Version != 2 {
		t.Errorf("stored record not updated: data=%s version=%d", fetched.Data, fetched.Version)
	}
}

func TestTaskListSaveRefreshesTTL(t *testing.T) {
	db := SetupTestDB(t)
	repo := tasks.NewTaskListRepo(db)
	service := tasks.NewTaskListService(repo)

	created, err := service.CreateTaskList("data", false, "", 0)
	if err != nil {
		t.Fatalf("failed to create task list: %v", err)
	}

	time.Sleep(1100 * time.Millisecond)

	saved, err := service.SaveTaskList(created.ID, 1, "data2")
	if err != nil {
		t.Fatalf("failed to save task list: %v", err)
	}

	if !saved.ExpiresAt.After(created.ExpiresAt) {
		t.Errorf("expected save to push expiry out: created=%v saved=%v", created.ExpiresAt, saved.ExpiresAt)
	}
}

func TestTaskListSaveVersionConflict(t *testing.T) {
	db := SetupTestDB(t)
	repo := tasks.NewTaskListRepo(db)
	service := tasks.NewTaskListService(repo)

	created, err := service.CreateTaskList("original", false, "", 0)
	if err != nil {
		t.Fatalf("failed to create task list: %v", err)
	}

	if _, err := service.SaveTaskList(created.ID, 1, "device-a"); err != nil {
		t.Fatalf("first save failed: %v", err)
	}

	// Second device still holds version 1
	_, err = service.SaveTaskList(created.ID, 1, "device-b")
	if !errors.Is(err, tasks.ErrVersionConflict) {
		t.Errorf("expected ErrVersionConflict, got %v", err)
	}

	fetched, err := service.GetTaskList(created.ID)
	if err != nil {
		t.Fatalf("failed to fetch task list: %v", err)
	}
	if fetched.Data != "device-a" || fetched.Version != 2 {
		t.Errorf("conflicting save must not modify stored record: data=%s version=%d", fetched.Data, fetched.Version)
	}
}

func TestTaskListSaveNotFound(t *testing.T) {
	db := SetupTestDB(t)
	repo := tasks.NewTaskListRepo(db)
	service := tasks.NewTaskListService(repo)

	_, err := service.SaveTaskList(shared.CreateID(tasks.IDLength), 1, "data")
	if !errors.Is(err, badger.ErrKeyNotFound) {
		t.Errorf("expected ErrKeyNotFound, got %v", err)
	}
}

func TestTaskListSaveDoesNotMutateEncryptionFields(t *testing.T) {
	db := SetupTestDB(t)
	repo := tasks.NewTaskListRepo(db)
	service := tasks.NewTaskListService(repo)

	created, err := service.CreateTaskList("ciphertext", true, "somesalt", 600000)
	if err != nil {
		t.Fatalf("failed to create task list: %v", err)
	}

	saved, err := service.SaveTaskList(created.ID, 1, "new-ciphertext")
	if err != nil {
		t.Fatalf("failed to save task list: %v", err)
	}

	if !saved.Encrypted || saved.Salt != "somesalt" || saved.KDFIterations != 600000 {
		t.Errorf("encryption fields mutated by save: encrypted=%v salt=%s iters=%d",
			saved.Encrypted, saved.Salt, saved.KDFIterations)
	}
}

func TestTaskListSequentialSaves(t *testing.T) {
	db := SetupTestDB(t)
	repo := tasks.NewTaskListRepo(db)
	service := tasks.NewTaskListService(repo)

	created, err := service.CreateTaskList("v1", false, "", 0)
	if err != nil {
		t.Fatalf("failed to create task list: %v", err)
	}

	version := created.Version
	for i := 2; i <= 4; i++ {
		saved, err := service.SaveTaskList(created.ID, version, "data")
		if err != nil {
			t.Fatalf("save %d failed: %v", i, err)
		}
		if saved.Version != i {
			t.Errorf("expected version %d, got %d", i, saved.Version)
		}
		version = saved.Version
	}
}

func TestTaskListConcurrentSaves(t *testing.T) {
	db := SetupTestDB(t)
	repo := tasks.NewTaskListRepo(db)
	service := tasks.NewTaskListService(repo)

	created, err := service.CreateTaskList("original", false, "", 0)
	if err != nil {
		t.Fatalf("failed to create task list: %v", err)
	}

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Go(func() {
			_, errs[i] = service.SaveTaskList(created.ID, 1, "concurrent")
		})
	}
	wg.Wait()

	successes, conflicts := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, tasks.ErrVersionConflict), errors.Is(err, badger.ErrConflict):
			conflicts++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}

	if successes != 1 || conflicts != 1 {
		t.Errorf("expected exactly one winner and one conflict, got %d successes and %d conflicts", successes, conflicts)
	}
}

func TestTaskListExpiry(t *testing.T) {
	db := SetupTestDB(t)
	repo := tasks.NewTaskListRepo(db)

	list := &tasks.TaskList{
		ID:        shared.CreateID(tasks.IDLength),
		Data:      "expiring",
		Version:   1,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
		ExpiresAt: time.Now().Add(1 * time.Second),
	}

	if err := repo.Create(list); err != nil {
		t.Fatalf("failed to create task list: %v", err)
	}

	time.Sleep(2 * time.Second)

	_, err := repo.GetByID(list.ID)
	if !errors.Is(err, badger.ErrKeyNotFound) {
		t.Errorf("expected expired list to be gone, got %v", err)
	}
}

func TestTaskListIDUniqueness(t *testing.T) {
	db := SetupTestDB(t)
	repo := tasks.NewTaskListRepo(db)
	service := tasks.NewTaskListService(repo)

	seen := make(map[string]bool)
	for i := 0; i < 100; i++ {
		created, err := service.CreateTaskList("data", false, "", 0)
		if err != nil {
			t.Fatalf("failed to create task list: %v", err)
		}
		if seen[created.ID] {
			t.Fatalf("duplicate id generated: %s", created.ID)
		}
		seen[created.ID] = true
	}
}

func TestCreateIDLengthAndAlphabet(t *testing.T) {
	const chars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_"

	id := shared.CreateID(21)
	if len(id) != 21 {
		t.Errorf("expected length 21, got %d", len(id))
	}
	for _, c := range id {
		if !strings.ContainsRune(chars, c) {
			t.Errorf("id contains unexpected character %q", c)
		}
	}

	if len(shared.CreateShort()) != 6 {
		t.Error("CreateShort must still return 6 characters")
	}
}

func TestTaskListRequestValidation(t *testing.T) {
	shared.InitValidator()

	valid := tasks.CreateTaskListRequest{Data: `{"schema":1}`, Encrypted: true, Salt: "somesalt", KDFIterations: 600000}
	if err := shared.Validate.Struct(valid); err != nil {
		t.Errorf("expected valid request to pass, got %v", err)
	}

	oversized := tasks.CreateTaskListRequest{Data: strings.Repeat("x", 262145)}
	if err := shared.Validate.Struct(oversized); err == nil {
		t.Error("expected oversized data to fail validation")
	}

	badIters := tasks.CreateTaskListRequest{Data: "{}", Encrypted: true, Salt: "somesalt", KDFIterations: 50}
	if err := shared.Validate.Struct(badIters); err == nil {
		t.Error("expected too-low kdf iterations to fail validation")
	}

	badVersion := tasks.SaveTaskListRequest{Data: "{}", Version: 0}
	if err := shared.Validate.Struct(badVersion); err == nil {
		t.Error("expected version 0 to fail validation")
	}
}
