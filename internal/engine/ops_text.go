package engine

import (
	"slices"

	"github.com/mcisback/montago-headless-video-editor/internal/effects"
	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
)

type KeyframeAddArgs struct {
	Clip   string  `json:"clip" jsonschema:"clip id"`
	Param  string  `json:"param" jsonschema:"parameter, such as opacity, x, y, scale, rotation, or db for audio gain; effect list marks animatable ones"`
	At     string  `json:"at" jsonschema:"time from the clip's start"`
	Value  float64 `json:"value" jsonschema:"value at that time"`
	Easing string  `json:"easing,omitempty" jsonschema:"toward the next keyframe: linear (default), hold, ease-in, ease-out, ease-in-out or cubic-bezier(x1,y1,x2,y2)"`
	Effect string  `json:"effect,omitempty" jsonschema:"effect id, needed only if several effects of the clip have the parameter; a missing transform, color-correction, blur or gain is added"`
}

type KeyframeRemoveArgs struct {
	Clip   string `json:"clip" jsonschema:"clip id"`
	Param  string `json:"param" jsonschema:"parameter"`
	At     string `json:"at,omitempty" jsonschema:"time from the clip's start; default all of the parameter's keyframes"`
	Effect string `json:"effect,omitempty" jsonschema:"effect id, if ambiguous"`
}

type KeyframeCopyArgs struct {
	From   string `json:"from" jsonschema:"clip to copy animation from"`
	To     string `json:"to" jsonschema:"clip to copy animation to; its keyframes of the same parameters are replaced"`
	Param  string `json:"param,omitempty" jsonschema:"only this parameter"`
	Offset string `json:"offset,omitempty" jsonschema:"shift the copied keyframes in time"`
}

// animated finds the effect of a clip that owns a parameter.
func (e *edit) animated(clip, param, effect string, create bool) (*project.Clip, *project.Effect, error) {
	t, c, err := e.unlockedClip(clip)
	if err != nil {
		return nil, nil, err
	}
	var found []*project.Effect
	for _, fx := range c.Effects {
		spec, _ := effects.Lookup(fx.Type)
		has := slices.ContainsFunc(spec.Params, func(p effects.Param) bool { return p.Name == param && p.Animatable })
		if effect == fx.ID || effect == "" && has {
			found = append(found, fx)
		}
	}
	switch {
	case len(found) == 1:
		return c, found[0], nil
	case len(found) > 1:
		return nil, nil, errs.New(errs.Conflict, "clip %s has several effects with %q", clip, param).WithHint("name one: %s or %s", found[0].ID, found[1].ID)
	case effect != "":
		return nil, nil, errs.New(errs.NotFound, "clip %s has no effect %q", clip, effect)
	case !create:
		return nil, nil, errs.New(errs.NotFound, "clip %s has no animated %q", clip, param)
	}
	spec, ok := effects.AnimatableOwner(t.Type, param)
	if !ok {
		return nil, nil, errs.New(errs.Validation, "no %s effect has an animatable parameter %q", t.Type, param).WithHint("see effect list")
	}
	fx := &project.Effect{ID: e.P.NewID("effect", nil), Type: spec.Type}
	c.Effects = append(c.Effects, fx)
	return c, fx, nil
}

func init() {
	define("keyframe_add", "Animate a parameter: set its value at a time within a clip. Replaces a keyframe at the same frame.", func(e *edit, a KeyframeAddArgs) (EffectResult, error) {
		n, err := e.frames(a.At)
		if err != nil {
			return EffectResult{}, err
		}
		c, fx, err := e.animated(a.Clip, a.Param, a.Effect, true)
		if err != nil {
			return EffectResult{}, err
		}
		if a.Easing == "linear" {
			a.Easing = ""
		}
		if n < 0 || n > c.DurationFrames {
			e.Warnings = append(e.Warnings, "the keyframe lies outside the clip")
		}
		if fx.Keyframes == nil {
			fx.Keyframes = map[string][]*effects.Keyframe{}
		}
		keys := slices.DeleteFunc(fx.Keyframes[a.Param], func(k *effects.Keyframe) bool { return k.Frame == n })
		keys = append(keys, &effects.Keyframe{Frame: n, Value: a.Value, Easing: a.Easing})
		slices.SortFunc(keys, func(x, y *effects.Keyframe) int { return int(x.Frame - y.Frame) })
		fx.Keyframes[a.Param] = keys
		spec, _ := effects.Lookup(fx.Type)
		return EffectResult{c.ID, fx}, spec.CheckKeyframes(fx.Keyframes)
	})
	define("keyframe_remove", "Remove one keyframe, or all of a parameter.", func(e *edit, a KeyframeRemoveArgs) (EffectResult, error) {
		at, err := e.optional(a.At)
		if err != nil {
			return EffectResult{}, err
		}
		c, fx, err := e.animated(a.Clip, a.Param, a.Effect, false)
		if err != nil {
			return EffectResult{}, err
		}
		before := len(fx.Keyframes[a.Param])
		keys := slices.DeleteFunc(fx.Keyframes[a.Param], func(k *effects.Keyframe) bool { return at == nil || k.Frame == *at })
		if len(keys) == before {
			return EffectResult{}, errs.New(errs.NotFound, "clip %s has no such keyframe of %q", c.ID, a.Param)
		}
		if fx.Keyframes[a.Param] = keys; len(keys) == 0 {
			delete(fx.Keyframes, a.Param)
		}
		return EffectResult{c.ID, fx}, nil
	})
	define("keyframe_copy", "Copy animation from one clip to another.", func(e *edit, a KeyframeCopyArgs) (ClipsResult, error) {
		_, src, err := e.unlockedClip(a.From)
		if err != nil {
			return ClipsResult{}, err
		}
		var offset int64
		if a.Offset != "" {
			if offset, err = e.frames(a.Offset); err != nil {
				return ClipsResult{}, err
			}
		}
		_, dst, err := e.unlockedClip(a.To)
		if err != nil {
			return ClipsResult{}, err
		}
		if src == dst {
			return ClipsResult{}, errs.New(errs.Usage, "from and to are the same clip")
		}
		copied := false
		for _, fx := range src.Effects {
			names := make([]string, 0, len(fx.Keyframes))
			for name := range fx.Keyframes {
				names = append(names, name)
			}
			slices.Sort(names)
			for _, name := range names {
				if a.Param != "" && a.Param != name {
					continue
				}
				_, to, err := e.animated(a.To, name, "", true)
				if err != nil {
					return ClipsResult{}, err
				}
				if to.Keyframes == nil {
					to.Keyframes = map[string][]*effects.Keyframe{}
				}
				var keys []*effects.Keyframe
				for _, k := range fx.Keyframes[name] {
					keys = append(keys, &effects.Keyframe{Frame: k.Frame + offset, Value: k.Value, Easing: k.Easing})
				}
				to.Keyframes[name] = keys
				copied = true
			}
		}
		if !copied {
			return ClipsResult{}, errs.New(errs.NotFound, "clip %s has no matching keyframes", a.From)
		}
		return e.views([]*project.Clip{dst}, nil)
	})

}
