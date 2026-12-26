package provider

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mcisback/montago-headless-video-editor/internal/errs"
	"github.com/mcisback/montago-headless-video-editor/internal/project"
)

// Config is the user's configuration. Projects cannot change it: opening someone
// else's project must not run a program or send data anywhere. It holds no
// credentials.
type Config struct {
	Preferences   map[string]string            `json:"preferences,omitempty"` // capability to provider
	Allowed       []string                     `json:"allowed,omitempty"`     // external services that may be used
	MaxCharacters int                          `json:"maxCharacters,omitempty"`
	Settings      map[string]map[string]string `json:"settings,omitempty"` // by provider
}

// DefaultMaxCharacters limits the text sent to a paid service in one request.
const DefaultMaxCharacters = 2000

// Home is the directory of the user's configuration and actors: MONTAGO_HOME, or
// montago in the system's directory for configuration.
func Home() (string, error) {
	if d := os.Getenv("MONTAGO_HOME"); d != "" {
		return filepath.Abs(d)
	}
	d, err := os.UserConfigDir()
	if err != nil {
		return "", errs.New(errs.Usage, "no directory for the configuration: %s", err).WithHint("set MONTAGO_HOME")
	}
	return filepath.Join(d, "montago"), nil
}

func configFile(dir string) string { return filepath.Join(dir, "providers.json") }

func (r *Registry) Config() (*Config, error) {
	c := &Config{}
	b, err := os.ReadFile(r.file)
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	} else if err == nil {
		d := json.NewDecoder(bytes.NewReader(b))
		d.DisallowUnknownFields()
		if err = d.Decode(c); err != nil {
			err = errs.New(errs.Validation, "%s is not valid: %s", r.file, err)
		}
	}
	if c.MaxCharacters == 0 {
		c.MaxCharacters = DefaultMaxCharacters
	}
	return c, err
}

func (r *Registry) update(edit func(*Config) error) (*Config, error) {
	unlock, err := project.Lock(r.file+".lock", "provider configuration")
	if err != nil {
		return nil, err
	}
	defer unlock()
	c, err := r.Config()
	if err != nil {
		return nil, err
	}
	if err := edit(c); err != nil {
		return nil, err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return nil, err
	}
	return c, project.WriteAtomic(r.file, append(b, '\n'))
}

// CheckPreference reports a provider that does not have the capability.
func (r *Registry) CheckPreference(capability, id string) error {
	if !slices.Contains(Capabilities, capability) {
		return errs.New(errs.Usage, "unknown capability %q", capability).WithHint("use one of %s", strings.Join(Capabilities, ", "))
	}
	if id == "" {
		return nil
	}
	p, err := r.Get(id)
	if err == nil && p.Spec().Capability != capability {
		err = errs.New(errs.Usage, "provider %s does %s, not %s", id, p.Spec().Capability, capability)
	}
	return err
}

// Prefer sets the user's provider for a capability; "" removes it.
func (r *Registry) Prefer(capability, id string) (*Config, error) {
	if err := r.CheckPreference(capability, id); err != nil {
		return nil, err
	}
	return r.update(func(c *Config) error {
		if c.Preferences == nil {
			c.Preferences = map[string]string{}
		}
		if c.Preferences[capability] = id; id == "" {
			delete(c.Preferences, capability)
		}
		return nil
	})
}

// Allow permits or forbids an external service.
func (r *Registry) Allow(id string, allow bool, maxCharacters int) (*Config, error) {
	p, err := r.Get(id)
	if err != nil {
		return nil, err
	}
	if !p.Spec().Cloud {
		return nil, errs.New(errs.Usage, "%s runs on this computer and needs no permission", id)
	}
	if maxCharacters < 0 {
		return nil, errs.New(errs.Usage, "the limit cannot be negative")
	}
	return r.update(func(c *Config) error {
		c.Allowed = slices.DeleteFunc(c.Allowed, func(x string) bool { return x == id })
		if allow {
			c.Allowed = append(c.Allowed, id)
		}
		if maxCharacters > 0 {
			c.MaxCharacters = maxCharacters
		}
		return nil
	})
}

// Configure changes settings of a provider; empty values remove them.
func (r *Registry) Configure(id string, settings map[string]string) (*Config, error) {
	p, err := r.Get(id)
	if err != nil {
		return nil, err
	}
	known := p.Spec().Settings
	return r.update(func(c *Config) error {
		if c.Settings == nil {
			c.Settings = map[string]map[string]string{}
		}
		if c.Settings[id] == nil {
			c.Settings[id] = map[string]string{}
		}
		for k, v := range settings {
			if _, ok := known[k]; !ok {
				names := []string{}
				for n := range known {
					names = append(names, n)
				}
				slices.Sort(names)
				return errs.New(errs.Usage, "provider %s has no setting %q", id, k).WithHint("settings: %s. Credentials are read from the environment only", strings.Join(names, ", "))
			}
			if c.Settings[id][k] = v; v == "" {
				delete(c.Settings[id], k)
			}
		}
		return nil
	})
}
