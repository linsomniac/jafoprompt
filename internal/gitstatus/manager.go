package gitstatus

import (
	"context"
	"sync"
	"time"
)

type Runner func(context.Context, string) (Status, error)

// Update reports the completion of a Git check. Failed checks are also
// reported so a lazy worker knows it can exit instead of lingering forever.
type Update struct {
	Repo    string
	Status  Status
	Success bool
}

type Job struct {
	Repo    string
	Started time.Time
	done    chan struct{}
	cancel  context.CancelFunc

	mu      sync.RWMutex
	success bool
}

func (j *Job) Done() <-chan struct{} { return j.done }

func (j *Job) Success() bool {
	j.mu.RLock()
	defer j.mu.RUnlock()
	return j.success
}

// Manager belongs to one transient shell worker. It permits one Git child and
// remembers only the latest different repository requested while that child is
// active. Repeated prompts therefore cannot accumulate Git processes or a long
// queue of obsolete checks.
type Manager struct {
	mu        sync.Mutex
	runner    Runner
	hardLimit time.Duration
	cache     map[string]Status
	active    *Job
	pending   string
	closed    bool
	subs      map[int]chan Update
	nextSubID int
}

func NewManager(hardLimit time.Duration, runner Runner) *Manager {
	if runner == nil {
		runner = Run
	}
	return &Manager{
		runner:    runner,
		hardLimit: hardLimit,
		cache:     make(map[string]Status),
		subs:      make(map[int]chan Update),
	}
}

// Request returns the repository cache and the job capable of refreshing it.
// started is true only when this request launched the job, which is the only
// case where the caller should spend its 250 ms foreground budget waiting.
func (m *Manager) Request(cwd string) (repo string, cached Status, hasCache bool, job *Job, started bool) {
	repo, ok := DiscoverRepo(cwd)
	if !ok {
		m.mu.Lock()
		// A non-repository is also a latest-interest decision: discard an
		// obsolete queued repository, but let the one active check finish.
		m.pending = ""
		m.mu.Unlock()
		return "", Status{}, false, nil, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cached, hasCache = m.cache[repo]
	if m.closed {
		return repo, cached, hasCache, nil, false
	}
	switch {
	case m.active == nil:
		job = m.startLocked(repo)
		started = true
	case m.active.Repo == repo:
		// The latest prompt is interested in the active repository again, so
		// any older pending repository is obsolete.
		m.pending = ""
		job = m.active
	default:
		// Coalesce every different-repository request to the latest one.
		m.pending = repo
	}
	return repo, cached, hasCache, job, started
}

func (m *Manager) Cached(repo string) (Status, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.cache[repo]
	return s, ok
}

func (m *Manager) Idle() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.active == nil && m.pending == ""
}

func (m *Manager) Subscribe() (<-chan Update, func()) {
	m.mu.Lock()
	id := m.nextSubID
	m.nextSubID++
	ch := make(chan Update, 8)
	m.subs[id] = ch
	m.mu.Unlock()
	return ch, func() {
		m.mu.Lock()
		delete(m.subs, id)
		m.mu.Unlock()
	}
}

func (m *Manager) startLocked(repo string) *Job {
	ctx, cancel := context.WithTimeout(context.Background(), m.hardLimit)
	job := &Job{Repo: repo, Started: time.Now(), done: make(chan struct{}), cancel: cancel}
	m.active = job
	go m.run(ctx, job)
	return job
}

func (m *Manager) run(ctx context.Context, job *Job) {
	status, err := m.runner(ctx, job.Repo)
	job.cancel()

	job.mu.Lock()
	job.success = err == nil
	job.mu.Unlock()

	m.mu.Lock()
	if err == nil {
		m.cache[job.Repo] = status
	}
	close(job.done)
	if m.active == job {
		m.active = nil
	}
	if !m.closed && m.pending != "" {
		next := m.pending
		m.pending = ""
		m.startLocked(next)
	}
	subscribers := make([]chan Update, 0, len(m.subs))
	for _, ch := range m.subs {
		subscribers = append(subscribers, ch)
	}
	m.mu.Unlock()

	update := Update{Repo: job.Repo, Status: status, Success: err == nil}
	for _, ch := range subscribers {
		select {
		case ch <- update:
		default:
		}
	}
}

// Close cancels and reaps the one possible child before its worker exits.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	m.pending = ""
	job := m.active
	m.mu.Unlock()
	if job != nil {
		job.cancel()
		<-job.done
	}
}
