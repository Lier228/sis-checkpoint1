# Student Transcript

A Go console application for the SIS project. It maintains a shared course catalog and student grades, then processes transcript tasks to calculate letter grades, credit totals, a weighted average score, and GPA on a 4.0 scale.

Twelve workers calculate transcripts. The interactive menu accepts requests from multiple students while workers process transcripts in the background. Students, tasks, and results are stored in memory and are lost when the application exits.

## Checkpoint 2 progress

- [x] Protect student records, the course catalog, tasks, and ID counters with a single `sync.Mutex`.
- [x] Update task states under the service lock. Calculate GPA outside the lock so other callers can read task status. Store the result and final state together.
- [x] Test concurrent grade updates, unique task IDs, and two callers attempting to process the same task. These tests pass with `go test -race ./...`.
- [x] `SubmitTask(id)` accepts a pending task into a buffered channel with six waiting slots and marks it as `queued`. A full queue returns `ErrQueueFull` and leaves the task pending for retry. Submitting an already queued or processed task returns `ErrInvalidState`.
- [x] Twelve workers read from the same queue. A test holds all twelve calculations open, fills all six waiting slots, retries a rejected task, and checks each stored transcript.
- [x] On exit, `Shutdown` closes the queue under the service lock. All workers finish accepted tasks and exit before `Wait` returns. Later submissions return `ErrStopped`.
- [x] Test submission during shutdown, completion of accepted tasks, rejection after shutdown, and repeated shutdown.

## Requirements

- Go 1.27
- No external dependencies

## Run

Run these commands from the project directory containing `go.mod`:

```sh
go run ./cmd/sis
```

To run an example with two students:

```sh
go run ./cmd/sis --demo
```

The console menu is in Russian:

| Option | Action |
|---|---|
| 1 | Add a student |
| 2 | List students and their grades |
| 3 | Assign or correct a grade |
| 4 | Request a transcript |
| 5 | Create a course in the shared catalog |
| 6 | List available courses |
| 7 | View request statuses and completed transcripts |
| 0 | Exit |

Create courses once using option 5, providing a name and credit count. Add a student, then use option 3 to select the student and an existing course by its displayed ID and enter a score. Invalid student or course selections redisplay the corresponding list; enter 0 to cancel selection. Enter 999 to cancel score entry. Grading never creates courses or asks for a course name or credits. Selecting an already assigned course updates that student's score.

Use option 4 to select a student and request a transcript. The menu returns as soon as the request is accepted. If the queue is full, try option 4 again later. Option 7 lists requests in submission order with the student name, current status, and full transcript or error when available. Open it again to refresh.

## Input Rules

- Student and course names must be non-empty UTF-8 text without control characters.
- Scores must be integers from 0 to 100.
- Credits must be positive integers; their total must fit in an `int`.
- Course names must be unique in the catalog, ignoring case and surrounding whitespace.
- Grades can reference only existing students and catalog courses. Each student has at most one grade per course.
- A transcript task requires at least one graded course.

Invalid input, unknown IDs, and invalid task operations return errors.

## Grading and Calculations

| Score | Letter | Grade points |
|---|---|---|
| 95-100 | A | 4.00 |
| 90-94 | A- | 3.67 |
| 85-89 | B+ | 3.33 |
| 80-84 | B | 3.00 |
| 75-79 | B- | 2.67 |
| 70-74 | C+ | 2.33 |
| 65-69 | C | 2.00 |
| 60-64 | C- | 1.67 |
| 55-59 | D+ | 1.33 |
| 50-54 | D | 1.00 |
| 0-49 | F | 0.00 |

```text
GPA = sum(grade points * course credits) / total credits
Average score = sum(score * course credits) / total credits
Earned credits = sum(credits for courses with a score of at least 50)
```

Failed courses count toward total credits and the GPA denominator. Results are rounded to two decimal places only when displayed. This project uses a simplified grading scale without retakes, FX, or other special grades.

For example, scores of 95 in a 5-credit course and 85 in a 3-credit course produce a weighted average of 91.25 and a GPA of 3.75 when displayed.

## Task Lifecycle

In this project, a task is one transcript calculation. Each task has a unique ID, an input snapshot, a state, and a stored result. These are required by the [Checkpoint 1 specification](https://github.com/salikhP/GOLANG-FALL-2026-KBTU/blob/main/sis/SIS_CP1_SPECIFICATION.md).

```text
pending -> queued -> processing -> completed
                                -> failed
```

`SubmitTask` returns as soon as the queue accepts the task. Each worker takes one ID, marks the task as processing, calculates the transcript outside the lock, and saves the result under that ID. The interactive menu creates and submits each request in one operation. A rejected request leaves no entry in the menu history. The demo uses `ProcessTask` to wait for each result.

Successful processing stores the transcript; a calculator error stores the failure message. Reprocessing an active or finished task is rejected. Generating again creates a new task using current grades, preserving earlier results.

## Project Structure

```text
cmd/sis/
  main.go             Program entry point
  console.go          Menu, selection, input, and transcript output
  demo.go             Sample students and grades
  main_test.go        Console workflow tests
internal/transcript/
  model.go            Domain types, validation, and errors
  calculator.go       Grade conversion and transcript calculations
  calculator_test.go  Grading and calculation tests
  service.go          Student records, course catalog, and transcript generation
  service_test.go     Task operations, states, and data isolation tests
go.mod
README.md
```

The console handles input and output. The service owns the request history and task states.

`Service` stores students, catalog courses, and tasks in separate maps. A `Course` contains its ID, name, and credits. A student's `Enrollment` contains only the course ID and that student's score. Task inputs resolve these references into independent snapshots. The service uses the `Processor` interface for calculation, implemented by `Calculator`. Returned slices are copied to prevent callers from modifying stored records.

## Verification

```sh
gofmt -l .
go build ./...
go vet ./...
go test ./...
go test -race ./...
```

`gofmt -l .` should produce no output. Tests cover task creation, invalid input, retrieval, missing IDs, processing, result correctness, task states, invalid operations, and multiple independent tasks. Additional tests check catalog duplicates, invalid course selection, score corrections, and independent grades for a shared course. Table-driven tests check grade boundaries and validation rules.
