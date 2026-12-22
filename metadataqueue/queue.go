// Package metadataqueue provides a worker queue for CBZ metadata operations
// (Check and Repair). Up to 4 tasks may run in parallel, but never for the same
// title at the same time. Callers that touch widgets must marshal back to the UI
// thread themselves (e.g. via fyne.Do).
package metadataqueue

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
)

const defaultWorkers = 4

// Job is one queued or running metadata operation shown in the UI.
type Job struct {
	Action  string
	Title   string
	Chapter string
}

// Status is a snapshot of the queue. Jobs lists the running job first (when
// present) followed by the pending jobs in execution order.
type Status struct {
	Running int
	Queued  int
	Jobs    []Job
}

// IsIdle reports whether nothing is queued or running.
func (s Status) IsIdle() bool {
	return s.Running == 0 && s.Queued == 0
}

// Task describes one metadata operation.
type Task struct {
	// Action is the human readable operation name, e.g. "Check" or "Repair".
	Action string
	// Title is the manga title shown in status and dialogs.
	Title string
	// Chapter is the chapter label shown in status and dialogs.
	Chapter string
	// TitleKey serializes work for one title. Tasks sharing a key never run at
	// the same time. Defaults to Title when empty.
	TitleKey string

	// DedupeKey rejects duplicate submissions while an earlier task with the
	// same key is still pending or running. Optional.
	DedupeKey string

	// Run performs the operation. Required.
	Run func(ctx context.Context) error

	// OnSuccess runs exactly once when Run succeeds.
	OnSuccess func()
	// OnError runs exactly once when Run fails or the queue is closed.
	OnError func(err error)
}

// Queue is a bounded worker metadata queue with per-title serialization.
type Queue struct {
	mu       sync.Mutex
	pending  []*Task
	running  map[*Task]context.CancelFunc
	titleRun map[string]bool
	dedupe   map[string]bool

	listener func(Status)

	ctx     context.Context
	cancel  context.CancelFunc
	wake    chan struct{}
	wg      sync.WaitGroup
	workers int
}

// ErrClosed is returned to tasks that never ran because the queue closed.
var ErrClosed = fmt.Errorf("metadata queue closed")

// ErrCanceled is returned to tasks canceled by user request.
var ErrCanceled = fmt.Errorf("metadata task canceled")

var (
	globalQueue *Queue
	queueOnce   sync.Once
)

// Get returns the process-wide metadata queue.
func Get() *Queue {
	queueOnce.Do(func() {
		globalQueue = NewQueue()
	})
	return globalQueue
}

// NewQueue creates and starts a queue with defaultWorkers workers.
func NewQueue() *Queue {
	return NewQueueWithWorkers(defaultWorkers)
}

// NewQueueWithWorkers creates and starts a queue.
func NewQueueWithWorkers(workers int) *Queue {
	if workers <= 0 {
		workers = defaultWorkers
	}
	ctx, cancel := context.WithCancel(context.Background())
	q := &Queue{
		running:  make(map[*Task]context.CancelFunc),
		titleRun: make(map[string]bool),
		dedupe:   make(map[string]bool),
		ctx:      ctx,
		cancel:   cancel,
		wake:     make(chan struct{}, 1),
		workers:  workers,
	}
	q.wg.Add(workers)
	for i := 0; i < workers; i++ {
		go q.run()
	}
	return q
}

// SetListener registers a callback invoked whenever the queue status changes,
// plus once immediately with the current status. Callbacks run on the queue
// worker or the submitting goroutine, so UI callers must marshal to their UI
// thread. Pass nil to detach.
func (q *Queue) SetListener(fn func(Status)) {
	q.mu.Lock()
	q.listener = fn
	snapshot := q.snapshotLocked()
	q.mu.Unlock()
	if fn != nil {
		fn(snapshot)
	}
}

// Status returns a snapshot of the current queue status.
func (q *Queue) Status() Status {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.snapshotLocked()
}

func titleKey(task *Task) string {
	if task == nil {
		return ""
	}
	if k := strings.TrimSpace(task.TitleKey); k != "" {
		return k
	}
	return strings.TrimSpace(task.Title)
}

// Submit enqueues a metadata task. It returns false when the task is malformed,
// duplicates a pending/running DedupeKey, or the queue is closed.
func (q *Queue) Submit(task *Task) bool {
	if task == nil || task.Run == nil {
		log.Printf("[MetadataQueue] Rejected malformed task")
		return false
	}

	q.mu.Lock()
	if q.ctx.Err() != nil {
		q.mu.Unlock()
		log.Printf("[MetadataQueue] Queue closed - dropping %s for %s %s",
			task.Action, task.Title, task.Chapter)
		return false
	}
	if task.DedupeKey != "" && q.dedupe[task.DedupeKey] {
		q.mu.Unlock()
		return false
	}
	if task.DedupeKey != "" {
		q.dedupe[task.DedupeKey] = true
	}
	q.pending = append(q.pending, task)
	log.Printf("[MetadataQueue] Queued %s for %s %s",
		task.Action, task.Title, task.Chapter)
	q.notifyLocked()
	q.mu.Unlock()

	select {
	case q.wake <- struct{}{}:
	default:
	}
	return true
}

// Close stops the worker. The running task sees a cancelled context, pending
// tasks receive OnError, and Close waits for the worker to exit.
func (q *Queue) Close() {
	q.cancel()
	q.wg.Wait()
}

func (q *Queue) run() {
	defer q.wg.Done()
	for {
		select {
		case <-q.ctx.Done():
			q.drain()
			return
		case <-q.wake:
		}

		for {
			task, taskCtx := q.next()
			if task == nil {
				break
			}

			log.Printf("[MetadataQueue] Running %s for %s %s",
				task.Action, task.Title, task.Chapter)
			err := q.safeRun(task, taskCtx)
			switch {
			case q.ctx.Err() != nil:
				err = ErrClosed
			case taskCtx.Err() != nil:
				err = ErrCanceled
			case err != nil:
				log.Printf("[MetadataQueue] ✗ %s for %s %s failed: %v",
					task.Action, task.Title, task.Chapter, err)
			default:
				log.Printf("[MetadataQueue] ✓ %s for %s %s finished",
					task.Action, task.Title, task.Chapter)
			}

			q.finish(task)
			if err == nil {
				task.OnSuccessSafe()
			} else {
				task.OnErrorSafe(err)
			}

			if q.ctx.Err() != nil {
				q.drain()
				return
			}
		}
	}
}

func (q *Queue) next() (*Task, context.Context) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i, task := range q.pending {
		key := titleKey(task)
		if key != "" && q.titleRun[key] {
			continue
		}
		q.pending = append(q.pending[:i], q.pending[i+1:]...)
		ctx, cancel := context.WithCancel(q.ctx)
		q.running[task] = cancel
		if key != "" {
			q.titleRun[key] = true
		}
		q.notifyLocked()
		return task, ctx
	}
	return nil, nil
}

func (q *Queue) finish(task *Task) {
	q.mu.Lock()
	delete(q.running, task)
	key := titleKey(task)
	if key != "" {
		delete(q.titleRun, key)
	}
	if task.DedupeKey != "" {
		delete(q.dedupe, task.DedupeKey)
	}
	q.notifyLocked()
	q.mu.Unlock()

	// Title became free; wake workers blocked by title serialization.
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *Queue) drain() {
	for {
		q.mu.Lock()
		if len(q.pending) == 0 {
			q.mu.Unlock()
			return
		}
		task := q.pending[0]
		q.pending = q.pending[1:]
		if task.DedupeKey != "" {
			delete(q.dedupe, task.DedupeKey)
		}
		q.notifyLocked()
		q.mu.Unlock()
		task.OnErrorSafe(ErrClosed)
	}
}

// Cancel clears pending tasks and cancels running tasks. Pending tasks get
// ErrCanceled. Running tasks must observe ctx in Run to stop promptly.
func (q *Queue) Cancel() {
	q.mu.Lock()
	pending := q.pending
	q.pending = nil
	for _, task := range pending {
		if task.DedupeKey != "" {
			delete(q.dedupe, task.DedupeKey)
		}
	}
	cancels := make([]context.CancelFunc, 0, len(q.running))
	for _, cancel := range q.running {
		cancels = append(cancels, cancel)
	}
	q.notifyLocked()
	q.mu.Unlock()

	for _, cancel := range cancels {
		cancel()
	}
	for _, task := range pending {
		task.OnErrorSafe(ErrCanceled)
	}

	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *Queue) snapshotLocked() Status {
	jobs := make([]Job, 0, len(q.pending)+len(q.running))
	for task := range q.running {
		jobs = append(jobs, Job{Action: task.Action, Title: task.Title, Chapter: task.Chapter})
	}
	for _, task := range q.pending {
		jobs = append(jobs, Job{Action: task.Action, Title: task.Title, Chapter: task.Chapter})
	}
	return Status{Running: len(q.running), Queued: len(q.pending), Jobs: jobs}
}

func (q *Queue) notifyLocked() {
	if q.listener != nil {
		q.listener(q.snapshotLocked())
	}
}

func (q *Queue) safeRun(task *Task, ctx context.Context) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic in metadata task for %s %s: %v",
				task.Title, task.Chapter, r)
		}
	}()
	return task.Run(ctx)
}

// OnSuccessSafe invokes OnSuccess if set.
func (t *Task) OnSuccessSafe() {
	if t.OnSuccess != nil {
		t.OnSuccess()
	}
}

// OnErrorSafe invokes OnError if set.
func (t *Task) OnErrorSafe(err error) {
	if t.OnError != nil {
		t.OnError(err)
	}
}
