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

// Kinds of jobs.
const (
	RenderJob     = "render"     // the result is a *render.Result
	TranscribeJob = "transcribe" // the result is a *TranscribeResult
	CheckJob      = "check"      // the result is a *CheckReport
	SpeakJob      = "speak"      // the result is a *SpeakResult
)

// Job is work done in the background. Its record is kept beside the project.
type Job struct {
	ID       string          `json:"id"`
	Kind     string          `json:"kind"`
	State    string          `json:"state"`
	Output   string          `json:"output,omitempty"`
	Created  time.Time       `json:"created"`
	Finished *time.Time      `json:"finished,omitempty"`
	Progress render.Progress `json:"progress"`
	Result   any             `json:"result,omitempty"`
	Error    *errs.Error     `json:"error,omitempty"`
}

func (j *Job) done() bool { return j.State != Queued && j.State != Running }

// Jobs runs renders and other long work in the background, a bounded number at a time.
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
	return m.start(s, RenderJob, out.Path, plan.Frames, func(ctx context.Context, report func(render.Progress)) (any, error) {
		return render.Run(ctx, m.eng.Tools, plan, out, report)
	})
}

// Transcribe starts speech recognition, or reuses a stored transcript.
func (m *Jobs) Transcribe(ctx context.Context, r TranscribeRequest) (*Job, error) {
	s, err := m.eng.Store(r.Project)
	if err != nil {
		return nil, err
	}
	t, err := m.eng.prepareTranscription(ctx, r)
	if err != nil {
		return nil, err
	}
	return m.start(s, TranscribeJob, "", 0, func(ctx context.Context, _ func(render.Progress)) (any, error) { return m.eng.transcribe(ctx, t) })
}

// Check starts a quality check.
func (m *Jobs) Check(_ context.Context, r CheckRequest) (*Job, error) {
	if _, _, err := m.eng.Load(r.Project); err != nil {
		return nil, err
	}
	s, err := m.eng.Store(r.Project)
	if err != nil {
		return nil, err
	}
	return m.start(s, CheckJob, "", 0, func(ctx context.Context, _ func(render.Progress)) (any, error) { return m.eng.Check(ctx, r) })
}

// Speak starts generating footage of an actor.
func (m *Jobs) Speak(ctx context.Context, r SpeakRequest) (*Job, error) {
	p, err := m.eng.PlanSpeech(ctx, r)
	if err != nil {
		return nil, err
	}
	return m.start(p.store, SpeakJob, p.Output, p.Frames, func(ctx context.Context, report func(render.Progress)) (any, error) {
		return m.eng.speak(ctx, p, report)
	})
}

type work func(ctx context.Context, report func(render.Progress)) (any, error)

func (m *Jobs) start(s project.Store, kind, output string, frames int64, do work) (*Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx.Err() != nil {
		return nil, errs.New(errs.Canceled, "the server is shutting down")
	}
	for _, a := range m.active {
		if output != "" && a.job.Output == output && !a.job.done() {
			return nil, errs.New(errs.Conflict, "job %s is already writing %s", a.job.ID, output)
		}
	}
	id := "job_" + strings.ToLower(rand.Text()[:10])
	jctx, cancel := context.WithCancel(m.ctx)
	a := &activeJob{job: Job{ID: id, Kind: kind, State: Queued, Output: output, Created: time.Now().UTC(), Progress: render.Progress{Frames: frames}},
		file: filepath.Join(jobDir(s), id+".json"), cancel: cancel, done: make(chan struct{})}
	if err := a.save(); err != nil {
		cancel()
		return nil, err
	}
	m.active[id] = a
	m.wg.Add(1)
	go m.run(jctx, a, do)
	j := a.job
	return &j, nil
}

func (m *Jobs) run(ctx context.Context, a *activeJob, do work) {
	defer m.wg.Done()
	defer close(a.done)
	defer a.cancel()
	update := func(f func(*Job), save bool) {
		m.mu.Lock()
		defer m.mu.Unlock()
		f(&a.job)
		if save {
			// The record in memory counts while we run, so a missed beat does no harm.
			// But the last one must be written: Windows refuses while another process reads.
			for i := 0; a.save() != nil && a.job.done() && i < 20; i++ {
				time.Sleep(50 * time.Millisecond)
			}
		}
	}
	ended, beaten := make(chan struct{}), make(chan struct{})
	go func() {
		m.beat(a, update, ended)
		close(beaten)
	}()
	var res any
	var err error
	select {
	case <-ctx.Done():
		err = ctx.Err()
	case m.slots <- struct{}{}:
		update(func(j *Job) { j.State = Running }, true)
		res, err = do(ctx, func(p render.Progress) {
			update(func(j *Job) { j.Progress = p }, false)
		})
		<-m.slots
	}
	close(ended)
	<-beaten
	update(func(j *Job) {
		now := time.Now().UTC()
		j.Finished = &now
		if j.State = Succeeded; err == nil {
			j.Result = res
		} else {
			j.Error = errs.From(err)
			j.State = Failed
			if j.Error.Code == errs.Canceled {
				j.State = Canceled
			}
		}
	}, true)
}

// A running job rewrites its record regularly. This shows other processes its
// progress, and that it is alive.
const (
	beatEvery  = 2 * time.Second
	beatsStale = 15 * time.Second
)

// beat keeps the record fresh and looks for a request to cancel from another
// process, a file beside the record.
func (m *Jobs) beat(a *activeJob, update func(func(*Job), bool), ended <-chan struct{}) {
	request := a.file + ".cancel"
	defer os.Remove(request)
	t := time.NewTicker(beatEvery)
	defer t.Stop()
	for {
		select {
		case <-ended:
			return
		case <-t.C:
			if _, err := os.Lstat(request); err == nil {
				a.cancel()
			}
			update(func(*Job) {}, true)
		}
	}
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
		file := filepath.Join(jobDir(s), id+".json")
		for deadline := time.Now().Add(wait); ; {
			j, err := readJob(file)
			if err != nil || j.done() || !time.Now().Before(deadline) {
				return j, err
			}
			select {
			case <-time.After(min(500*time.Millisecond, time.Until(deadline))):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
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
	if j.Kind == "" { // written before there were other kinds
		j.Kind = RenderJob
	}
	if st, err := os.Stat(file); !j.done() && err == nil && time.Since(st.ModTime()) > beatsStale {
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
	} else if j, err := m.Get(ctx, projectPath, id, 0); err != nil || j.done() {
		return j, err
	} else if s, err := m.eng.Store(projectPath); err != nil {
		return nil, err
	} else if err := project.WriteAtomic(filepath.Join(jobDir(s), id+".json.cancel"), nil); err != nil {
		return nil, err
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
