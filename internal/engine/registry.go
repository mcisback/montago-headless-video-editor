package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
	"github.com/mcisback/montago-headless-video-editor/internal/rational"
	"github.com/mcisback/montago-headless-video-editor/internal/text"
	"github.com/mcisback/montago-headless-video-editor/internal/timeline"
)

// Op is one project edit. The registry of ops drives every interface.
type Op struct {
	Name        string
	Description string
	Args        reflect.Type
	Schema      *jsonschema.Schema

	resolved *jsonschema.Resolved
	run      func(*edit, json.RawMessage) (any, error)
}

// edit is the state of one transaction.
type edit struct {
	timeline.Editor
	ctx   context.Context
	eng   *Engine
	store project.Store
	fonts text.Fonts
}

var (
	ops   []*Op
	opMap = map[string]*Op{}
)

func Ops() []*Op               { return ops }
func LookupOp(name string) *Op { return opMap[name] }

func define[A, R any](name, desc string, f func(*edit, A) (R, error)) *Op {
	schema, err := jsonschema.For[A](nil)
	if err != nil {
		panic(name + ": " + err.Error())
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		panic(name + ": " + err.Error())
	}
	op := &Op{Name: name, Description: desc, Args: reflect.TypeFor[A](), Schema: schema, resolved: resolved,
		run: func(e *edit, raw json.RawMessage) (any, error) {
			var a A
			if err := json.Unmarshal(raw, &a); err != nil {
				return nil, errs.New(errs.Usage, "%s: %s", name, err)
			}
			return f(e, a)
		}}
	ops = append(ops, op)
	opMap[name] = op
	return op
}

func (o *Op) check(raw json.RawMessage) error {
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		return errs.New(errs.Usage, "%s: arguments must be a JSON object", o.Name)
	}
	if err := o.resolved.Validate(v); err != nil {
		return errs.New(errs.Usage, "%s: invalid arguments: %s", o.Name, err)
	}
	return nil
}

// Call is one operation with its arguments.
type Call struct {
	Op   string          `json:"op"`
	Args json.RawMessage `json:"args"`
}

// NewCall builds a Call from an argument struct.
func NewCall(op string, args any) (Call, error) {
	b, err := json.Marshal(args)
	return Call{op, b}, err
}

// ApplyResult reports a transaction.
type ApplyResult struct {
	Revision int      `json:"revision"`
	DryRun   bool     `json:"dryRun,omitempty"`
	Results  []any    `json:"results"`
	Warnings []string `json:"warnings"`
}

// Apply runs calls in order as one atomic revision: all succeed or nothing is
// written.
func (e *Engine) Apply(ctx context.Context, path string, calls []Call, dryRun bool) (*ApplyResult, error) {
	if len(calls) == 0 {
		return nil, errs.New(errs.Usage, "a transaction needs at least one operation")
	}
	s, err := e.Store(path)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(calls))
	for i, c := range calls {
		op := opMap[c.Op]
		if op == nil {
			return nil, errs.New(errs.NotFound, "unknown operation %q", c.Op)
		}
		if len(bytes.TrimSpace(c.Args)) == 0 {
			calls[i].Args = json.RawMessage("{}")
		}
		if err := op.check(calls[i].Args); err != nil {
			return nil, inCall(err, i, len(calls))
		}
		names[i] = c.Op
	}
	label := strings.Join(names, ", ")
	if len(names) > 4 {
		label = strings.Join(names[:3], ", ") + ", ..."
	}
	res := &ApplyResult{DryRun: dryRun, Results: []any{}, Warnings: []string{}}
	res.Revision, err = s.Update(label, !dryRun, func(p *project.Project) error {
		if err := p.Validate(); err != nil {
			return err
		}
		ed := &edit{Editor: timeline.Editor{P: p}, ctx: ctx, eng: e, store: s}
		for _, seq := range p.Sequences {
			for _, t := range seq.Tracks {
				for _, c := range t.Clips {
					for _, fx := range c.Effects {
						if fx.ID == "" { // hand-written files may omit effect ids
							fx.ID = p.NewID("effect", nil)
						}
					}
				}
			}
		}
		for i, c := range calls {
			if err := ctx.Err(); err != nil {
				return err
			}
			sync := ed.SyncOffsets()
			r, err := opMap[c.Op].run(ed, c.Args)
			if err != nil {
				return inCall(err, i, len(calls))
			}
			ed.DropBrokenTransitions()
			ed.WarnDesync(sync)
			res.Results = append(res.Results, r)
		}
		res.Warnings = append(res.Warnings, ed.Warnings...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

func inCall(err error, i, n int) error {
	if n == 1 {
		return err
	}
	e := *errs.From(err)
	e.Message = "operation " + rational.Int(int64(i+1)).Num().String() + ": " + e.Message + " (nothing was changed)"
	return &e
}
