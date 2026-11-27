package transcript

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
)

// Processor may be called concurrently for different tasks.
type Processor interface {
	Process(input TranscriptInput) (Transcript, error)
}

type queuedTask struct {
	id   uint64
	done chan error // Set when ProcessTask waits for the result.
}

// Service owns the in-memory data. Use NewService and do not copy a Service
type Service struct {
	mu            sync.Mutex // Guards all three maps, their contents, and the ID counters.
	students      map[uint64]Student
	courses       map[uint64]Course
	tasks         map[uint64]Task
	queue         chan queuedTask
	workers       sync.WaitGroup
	stopped       bool
	nextStudentID uint64
	nextCourseID  uint64
	nextTaskID    uint64
	processor     Processor
}

func NewService(processor Processor) (*Service, error) {
	if processor == nil {
		return nil, fmt.Errorf("%w: processor is required", ErrInvalidInput)
	}
	s := &Service{
		students: make(map[uint64]Student), courses: make(map[uint64]Course), tasks: make(map[uint64]Task),
		queue:         make(chan queuedTask, 6),
		nextStudentID: 1, nextCourseID: 1, nextTaskID: 1, processor: processor,
	}
	for range 12 {
		s.workers.Go(s.worker)
	}
	return s, nil
}

func (s *Service) Shutdown() {
	s.mu.Lock()
	if !s.stopped {
		s.stopped = true
		close(s.queue)
	}
	s.mu.Unlock()
	s.workers.Wait()
}

func (s *Service) AddStudent(name string) (Student, error) {
	if err := validateName(name); err != nil {
		return Student{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	student := Student{ID: s.nextStudentID, Name: strings.TrimSpace(name)}
	s.students[student.ID] = student
	s.nextStudentID++
	return student, nil
}

func (s *Service) GetStudent(id uint64) (Student, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.studentLocked(id)
}

func (s *Service) studentLocked(id uint64) (Student, error) {
	student, ok := s.students[id]
	if !ok {
		return Student{}, fmt.Errorf("%w: student %d", ErrNotFound, id)
	}
	return cloneStudent(student), nil
}

func (s *Service) ListStudents() []Student {
	s.mu.Lock()
	students := make([]Student, 0, len(s.students))
	for _, student := range s.students {
		students = append(students, cloneStudent(student))
	}
	s.mu.Unlock()
	sort.Slice(students, func(i, j int) bool { return students[i].ID < students[j].ID })
	return students
}

// AddCourse is the only operation that creates a catalog entry
func (s *Service) AddCourse(name string, credits int) (Course, error) {
	course := Course{Name: strings.TrimSpace(name), Credits: credits}
	if err := validateCourse(course); err != nil {
		return Course{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.courses {
		if strings.EqualFold(existing.Name, course.Name) {
			return Course{}, fmt.Errorf("%w: course %q already exists as #%d", ErrInvalidInput, course.Name, existing.ID)
		}
	}
	course.ID = s.nextCourseID
	s.courses[course.ID] = course
	s.nextCourseID++
	return course, nil
}

func (s *Service) GetCourse(id uint64) (Course, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.courseLocked(id)
}

func (s *Service) courseLocked(id uint64) (Course, error) {
	course, ok := s.courses[id]
	if !ok {
		return Course{}, fmt.Errorf("%w: course %d", ErrNotFound, id)
	}
	return course, nil
}

func (s *Service) ListCourses() []Course {
	s.mu.Lock()
	courses := make([]Course, 0, len(s.courses))
	for _, course := range s.courses {
		courses = append(courses, course)
	}
	s.mu.Unlock()
	sort.Slice(courses, func(i, j int) bool { return courses[i].ID < courses[j].ID })
	return courses
}

// SetScore links a student to an existing course or corrects an existing score. It never creates a course or changes another student's grade
func (s *Service) SetScore(studentID, courseID uint64, score int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	student, err := s.studentLocked(studentID)
	if err != nil {
		return err
	}
	course, err := s.courseLocked(courseID)
	if err != nil {
		return err
	}
	if err := validateScore(score); err != nil {
		return err
	}
	for i := range student.Enrollments {
		if student.Enrollments[i].CourseID == courseID {
			student.Enrollments[i].Score = score
			s.students[studentID] = student
			return nil
		}
	}
	totalCredits := course.Credits
	maxInt := int(^uint(0) >> 1)
	for _, enrollment := range student.Enrollments {
		existing, err := s.courseLocked(enrollment.CourseID)
		if err != nil {
			return err
		}
		if existing.Credits > maxInt-totalCredits {
			return fmt.Errorf("%w: total credits must fit in int", ErrInvalidInput)
		}
		totalCredits += existing.Credits
	}
	student.Enrollments = append(student.Enrollments, Enrollment{CourseID: courseID, Score: score})
	s.students[studentID] = student
	return nil
}

// GenerateTranscript waits for the finished transcript.
func (s *Service) GenerateTranscript(studentID uint64) (Transcript, error) {
	task, err := s.CreateTask(studentID)
	if err != nil {
		return Transcript{}, err
	}
	task, err = s.ProcessTask(task.ID)
	if err != nil {
		return Transcript{}, err
	}
	return *task.Result, nil
}

// RequestTranscript creates and submits one request from the interactive menu.
func (s *Service) RequestTranscript(studentID uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	task, err := s.createTaskLocked(studentID)
	if err != nil {
		return err
	}
	if err := s.submitLocked(task.ID, nil); err != nil {
		delete(s.tasks, task.ID)
		return err
	}
	return nil
}

func (s *Service) CreateTask(studentID uint64) (Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	task, err := s.createTaskLocked(studentID)
	return cloneTask(task), err
}

func (s *Service) createTaskLocked(studentID uint64) (Task, error) {
	student, err := s.studentLocked(studentID)
	if err != nil {
		return Task{}, err
	}
	input, err := s.inputForLocked(student)
	if err != nil {
		return Task{}, err
	}
	task := Task{ID: s.nextTaskID, Input: input, State: Pending}
	s.tasks[task.ID] = task
	s.nextTaskID++
	return task, nil
}

// SubmitTask queues a pending task and returns immediately if the queue is full.
func (s *Service) SubmitTask(id uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.submitLocked(id, nil)
}

func (s *Service) submitLocked(id uint64, done chan error) error {
	if s.stopped {
		return ErrStopped
	}
	task, ok := s.tasks[id]
	if !ok {
		return fmt.Errorf("%w: task %d", ErrNotFound, id)
	}
	if task.State != Pending {
		return fmt.Errorf("%w: task %d is %s", ErrInvalidState, id, task.State)
	}

	select {
	case s.queue <- queuedTask{id: id, done: done}:
		task.State = Queued
		s.tasks[id] = task
		return nil
	default:
		return ErrQueueFull
	}
}

func (s *Service) ListTasks() []Task {
	s.mu.Lock()
	tasks := make([]Task, 0, len(s.tasks))
	for _, task := range s.tasks {
		tasks = append(tasks, cloneTask(task))
	}
	s.mu.Unlock()
	sort.Slice(tasks, func(i, j int) bool { return tasks[i].ID < tasks[j].ID })
	return tasks
}

func (s *Service) GetTask(id uint64) (Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	task, ok := s.tasks[id]
	if !ok {
		return Task{}, fmt.Errorf("%w: task %d", ErrNotFound, id)
	}
	return cloneTask(task), nil
}

// ProcessTask submits a pending task and waits for its result.
func (s *Service) ProcessTask(id uint64) (Task, error) {
	done := make(chan error, 1)
	s.mu.Lock()
	err := s.submitLocked(id, done)
	s.mu.Unlock()
	if err != nil {
		return Task{}, err
	}
	processingErr := <-done
	task, err := s.GetTask(id)
	if processingErr != nil {
		return task, fmt.Errorf("process task %d: %w", id, processingErr)
	}
	return task, err
}

func (s *Service) worker() {
	for job := range s.queue {
		err := s.calculate(job.id)
		if job.done != nil {
			job.done <- err
		}
	}
}

func (s *Service) calculate(id uint64) error {
	s.mu.Lock()
	task := s.tasks[id]
	task.State = Processing
	s.tasks[id] = task
	s.mu.Unlock()

	result, err := s.processor.Process(cloneInput(task.Input))
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		task.State = Failed
		task.Failure = err.Error()
	} else {
		task.State = Completed
		task.Result = &result
	}
	s.tasks[id] = cloneTask(task)
	return err
}

func cloneStudent(student Student) Student {
	student.Enrollments = slices.Clone(student.Enrollments)
	return student
}

func (s *Service) inputForLocked(student Student) (TranscriptInput, error) {
	input := TranscriptInput{ID: student.ID, Name: student.Name,
		Courses: make([]CourseScore, 0, len(student.Enrollments))}
	for _, enrollment := range student.Enrollments {
		course, err := s.courseLocked(enrollment.CourseID)
		if err != nil {
			return TranscriptInput{}, err
		}
		input.Courses = append(input.Courses, CourseScore{Course: course, Score: enrollment.Score})
	}
	if err := validateCourses(input.Courses); err != nil {
		return TranscriptInput{}, err
	}
	return input, nil
}

func cloneInput(input TranscriptInput) TranscriptInput {
	input.Courses = slices.Clone(input.Courses)
	return input
}

func cloneTask(task Task) Task {
	task.Input = cloneInput(task.Input)
	if task.Result != nil {
		result := *task.Result
		result.Rows = slices.Clone(result.Rows)
		task.Result = &result
	}
	return task
}
