package tasks

import (
	"time"

	"github.com/piheta/seq.re/internal/shared"
)

// TaskListTTL is rolling: every save pushes expiry out again, so only lists
// idle this long are deleted.
const TaskListTTL = 90 * 24 * time.Hour

type TaskListService struct {
	taskListRepo *TaskListRepo
}

func NewTaskListService(taskListRepo *TaskListRepo) *TaskListService {
	return &TaskListService{
		taskListRepo: taskListRepo,
	}
}

func (s *TaskListService) CreateTaskList(data string, encrypted bool, salt string, kdfIterations int) (*TaskList, error) {
	list := TaskList{
		ID:            shared.CreateID(IDLength),
		Data:          data,
		Encrypted:     encrypted,
		Salt:          salt,
		KDFIterations: kdfIterations,
		Version:       1,
		CreatedAt:     time.Now(),
		UpdatedAt:     time.Now(),
		ExpiresAt:     time.Now().Add(TaskListTTL),
	}

	err := s.taskListRepo.Create(&list)
	if err != nil {
		return nil, err
	}

	return &list, nil
}

func (s *TaskListService) GetTaskList(id string) (*TaskList, error) {
	return s.taskListRepo.GetByID(id)
}

func (s *TaskListService) SaveTaskList(id string, expectedVersion int, data string) (*TaskList, error) {
	return s.taskListRepo.SaveWithVersion(id, expectedVersion, data, time.Now().Add(TaskListTTL))
}
