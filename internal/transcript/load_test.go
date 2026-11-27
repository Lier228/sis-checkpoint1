package transcript

import (
	"errors"
	"testing"
	"testing/synctest"
)

func TestBurst100(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		defer close(release)
		s := newTestService(t, processorFunc(func(input TranscriptInput) (Transcript, error) {
			<-release // Keep all workers busy during the burst
			return Calculator{}.Process(input)
		}))

		student := addStudent(t, s, "Student")
		course := addCourse(t, s, "Go", 3)
		setScore(t, s, student.ID, course.ID, 95)
		synctest.Wait() // All workers are waiting for a request

		const requests = 100
		results := make(chan error, requests)
		for range requests {
			go func() { results <- s.RequestTranscript(student.ID) }()
		}

		accepted := 0
		for range requests {
			err := <-results
			if err == nil {
				accepted++
			} else if !errors.Is(err, ErrQueueFull) {
				t.Fatal(err)
			}
		}
		if accepted != 18 {
			t.Fatalf("accepted %d requests, want 18 (12 workers and 6 waiting slots)", accepted)
		}
	})
}
