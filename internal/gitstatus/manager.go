package gitstatus

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type Runner func(context.Context, string) (Status, error)

type Update struct {
	Repo   string
	Status Status
}

type Job struct {
	Repo string
	done chan struct{}

	mu      sync.RWMutex
	success bool
}

func (j *Job) Done() <-chan struct{} { return j.done }

func (j *Job) Success() bool {
	j.mu.RLock()
	defer j.mu.RUnlock()
	return j.success
}

// Manager serializes every Git check. Requests for other repositories are
// de-duplicated in a FIFO rather than starting more child processes.
type Manager struct {
	mu        sync.Mutex
	runner    Runner
	hardLimit time.Duration
	cachePath string
	cache     map[string]Status
	active    *Job
	queue     []string
	queued    map[string]bool
	subs      map[int]chan Update
	nextSubID int
}

func NewManager(cachePath string, hardLimit time.Duration, runner Runner) *Manager {
	if runner == nil {
		runner = Run
	}
	m := &Manager{
		runner:    runner,
		hardLimit: hardLimit,
		cachePath: cachePath,
		cache:     make(map[string]Status),
		queued:    make(map[string]bool),
		subs:      make(map[int]chan Update),
	}
	m.load()
	return m
}

// Request returns the repository cache and the job capable of refreshing it.
// A nil job means another repository currently owns the one worker slot.
func (m *Manager) Request(cwd string) (repo string, cached Status, hasCache bool, job *Job) {
	repo, ok := DiscoverRepo(cwd)
	if !ok {
		return "", Status{}, false, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cached, hasCache = m.cache[repo]
	switch {
	case m.active == nil:
		job = m.startLocked(repo)
	case m.active.Repo == repo:
		job = m.active
	default:
		if !m.queued[repo] {
			m.queued[repo] = true
			m.queue = append(m.queue, repo)
		}
	}
	return repo, cached, hasCache, job
}

func (m *Manager) Cached(repo string) (Status, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.cache[repo]
	return s, ok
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
	job := &Job{Repo: repo, done: make(chan struct{})}
	m.active = job
	go m.run(job)
	return job
}

func (m *Manager) run(job *Job) {
	ctx, cancel := context.WithTimeout(context.Background(), m.hardLimit)
	status, err := m.runner(ctx, job.Repo)
	cancel()

	job.mu.Lock()
	job.success = err == nil
	job.mu.Unlock()

	m.mu.Lock()
	if err == nil {
		m.cache[job.Repo] = status
	}
	close(job.done)
	m.active = nil

	var subscribers []chan Update
	if err == nil {
		for _, ch := range m.subs {
			subscribers = append(subscribers, ch)
		}
	}
	if len(m.queue) > 0 {
		next := m.queue[0]
		m.queue = m.queue[1:]
		delete(m.queued, next)
		m.startLocked(next)
	}
	m.mu.Unlock()

	if err == nil {
		m.save()
		update := Update{Repo: job.Repo, Status: status}
		for _, ch := range subscribers {
			select {
			case ch <- update:
			default:
			}
		}
	}
}

func (m *Manager) load() {
	if m.cachePath == "" {
		return
	}
	data, err := os.ReadFile(m.cachePath)
	if err != nil {
		return
	}
	_ = json.Unmarshal(data, &m.cache)
	if m.cache == nil {
		m.cache = make(map[string]Status)
	}
}

func (m *Manager) save() {
	if m.cachePath == "" {
		return
	}
	m.mu.Lock()
	data, err := json.Marshal(m.cache)
	m.mu.Unlock()
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(m.cachePath), 0o700); err != nil {
		return
	}
	tmp := m.cachePath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err == nil {
		_ = os.Rename(tmp, m.cachePath)
	}
}
