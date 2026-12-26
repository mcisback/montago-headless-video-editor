package engine

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
	"github.com/mcisback/montago-headless-video-editor/internal/render"
)

// Job states.
const (
	Queued      = "queued"
	Running     = "running"
	Succeeded   = "succeeded"
	Failed      = "failed"
	Canceled    = "canceled"
	Interrupted = "interrupted" // the process hosting the job ended
)

// Job is a background render. Its record is kept beside the project.
type Job struct {
	ID       string          `json:"id"`
	State    string          `json:"state"`
	Output   string          `json:"output"`
	Created  time.Time       `json:"created"`
	Finished *time.Time      `json:"finished,omitempty"`
	Progress render.Progress `json:"progress"`
	Result   *render.Result  `json:"result,omitempty"`
	Error    *errs.Error     `json:"error,omitempty"`
}

func (j *Job) done() bool { return j.State != Queued && j.State != Running }

// Jobs runs renders in the background, a bounded number at a time.
type Jobs struct {
	eng    *Engine
	ctx    context.Context
	stop   context.CancelFunc
	slots  chan struct{}
	wg     sync.WaitGroup
	mu     sync.Mutex
	active map[string]*activeJob
}

type activeJob struct {
	job    Job
	file   string
	cancel context.CancelFunc
	done   chan struct{}
}

func NewJobs(e *Engine, parallel int) *Jobs {
	ctx, stop := context.WithCancel(context.Background())
	return &Jobs{eng: e, ctx: ctx, stop: stop, slots: make(chan struct{}, max(1, parallel)), active: map[string]*activeJob{}}
}

// Close cancels running jobs and waits for them.
func (m *Jobs) Close() { m.stop(); m.wg.Wait() }

func jobDir(s project.Store) string { return filepath.Join(s.StateDir(), "jobs") }

func (a *activeJob) save() error {
	b, err := json.MarshalIndent(a.job, "", "  ")
	if err != nil {
		return err
	}
	return project.WriteAtomic(a.file, b)
}

// Start validates a render completely, then queues it.
func (m *Jobs) Start(ctx context.Context, r RenderRequest) (*Job, error) {
	s, err := m.eng.Store(r.Project)
	if err != nil {
		return nil, err
	}
	plan, out, err := m.eng.Prepare(ctx, r)
	if err != nil {
		return nil, err
	}
	if _, err := render.Commands(m.eng.Tools, plan, out); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx.Err() != nil {
		return nil, errs.New(errs.Canceled, "the server is shutting down")
	}
	for _, a := range m.active {
		if a.job.Output == out.Path && !a.job.done() {
			return nil, errs.New(errs.Conflict, "job %s is already writing %s", a.job.ID, out.Path)
		}
	}
	id := "job_" + strings.ToLower(rand.Text()[:10])
	jctx, cancel := context.WithCancel(m.ctx)
	a := &activeJob{job: Job{ID: id, State: Queued, Output: out.Path, Created: time.Now().UTC(), Progress: render.Progress{Frames: plan.Frames}},
		file: filepath.Join(jobDir(s), id+".json"), cancel: cancel, done: make(chan struct{})}
	if err := a.save(); err != nil {
		cancel()
		return nil, err
	}
	m.active[id] = a
	m.wg.Add(1)
	go m.run(jctx, a, plan, out)
	j := a.job
	return &j, nil
}

func (m *Jobs) run(ctx context.Context, a *activeJob, plan *render.Plan, out render.Output) {
	defer m.wg.Done()
	defer close(a.done)
	defer a.cancel()
	update := func(f func(*Job), save bool) {
		m.mu.Lock()
		defer m.mu.Unlock()
		f(&a.job)
		if save {
			a.save() // the in-memory record stays authoritative while we run
		}
	}
	var res *render.Result
	var err error
	select {
	case <-ctx.Done():
		err = ctx.Err()
	case m.slots <- struct{}{}:
		update(func(j *Job) { j.State = Running }, true)
		res, err = render.Run(ctx, m.eng.Tools, plan, out, func(p render.Progress) {
			update(func(j *Job) { j.Progress = p }, false)
		})
		<-m.slots
	}
	update(func(j *Job) {
		now := time.Now().UTC()
		j.Finished, j.Result = &now, res
		j.State = Succeeded
		if err != nil {
			j.Error = errs.From(err)
			j.State = Failed
			if j.Error.Code == errs.Canceled {
				j.State = Canceled
			}
		}
	}, true)
}

var jobRE = regexp.MustCompile(`^job_[a-z0-9]{1,32}$`)

// Get returns a job, waiting up to wait for it to finish.
func (m *Jobs) Get(ctx context.Context, projectPath, id string, wait time.Duration) (*Job, error) {
	if !jobRE.MatchString(id) {
		return nil, errs.New(errs.Usage, "invalid job id %q", id)
	}
	m.mu.Lock()
	a := m.active[id]
	m.mu.Unlock()
	if a == nil {
		s, err := m.eng.Store(projectPath)
		if err != nil {
			return nil, err
		}
		return readJob(filepath.Join(jobDir(s), id+".json"))
	}
	if wait > 0 {
		t := time.NewTimer(wait)
		defer t.Stop()
		select {
		case <-a.done:
		case <-t.C:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	j := a.job
	return &j, nil
}

func readJob(file string) (*Job, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, errs.New(errs.NotFound, "no job %q", strings.TrimSuffix(filepath.Base(file), ".json"))
	}
	j := &Job{}
	if err := json.Unmarshal(b, j); err != nil {
		return nil, err
	}
	if !j.done() {
		j.State = Interrupted
	}
	return j, nil
}

func (m *Jobs) Cancel(ctx context.Context, projectPath, id string) (*Job, error) {
	m.mu.Lock()
	a := m.active[id]
	m.mu.Unlock()
	if a != nil {
		a.cancel()
	}
	return m.Get(ctx, projectPath, id, 10*time.Second)
}

// List returns a project's jobs, newest first.
func (m *Jobs) List(projectPath string) ([]*Job, error) {
	s, err := m.eng.Store(projectPath)
	if err != nil {
		return nil, err
	}
	files, _ := filepath.Glob(filepath.Join(jobDir(s), "job_*.json"))
	out := []*Job{}
	for _, f := range files {
		if j, err := m.Get(context.Background(), projectPath, strings.TrimSuffix(filepath.Base(f), ".json"), 0); err == nil {
			out = append(out, j)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out, nil
}
