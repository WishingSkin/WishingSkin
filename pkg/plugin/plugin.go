// Package plugin contains the public contracts for source-built and executable plugins.
package plugin

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"time"
	"unicode/utf8"
)

var idPattern = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*$`)

type PageContribution struct {
	ID    string `json:"id"`
	Area  string `json:"area"`
	Label string `json:"label"`
}

type TaskDeclaration struct {
	ID       string `json:"id"`
	Schedule string `json:"schedule"`
}

type Manifest struct {
	Name              string             `json:"name,omitempty"`
	Description       string             `json:"description,omitempty"`
	ID                string             `json:"id"`
	Version           string             `json:"version"`
	Dependencies      []string           `json:"dependencies"`
	SettingsNamespace string             `json:"settingsNamespace"`
	MigrationVersion  int                `json:"migrationVersion"`
	Routes            []string           `json:"routes"`
	Capabilities      []string           `json:"capabilities"`
	Events            []string           `json:"events"`
	Pages             []PageContribution `json:"pages"`
	Tasks             []TaskDeclaration  `json:"tasks"`
	Permissions       []string           `json:"permissions"`
	Settings          []SettingField     `json:"settings,omitempty"`
}

func (m Manifest) Validate() error {
	if !idPattern.MatchString(m.ID) || len(m.ID) > 64 {
		return fmt.Errorf("invalid plugin id %q", m.ID)
	}
	if m.Version == "" || m.SettingsNamespace == "" {
		return fmt.Errorf("plugin %q requires version and settings namespace", m.ID)
	}
	if !idPattern.MatchString(m.SettingsNamespace) {
		return fmt.Errorf("invalid settings namespace %q", m.SettingsNamespace)
	}
	if len(m.Settings) > 32 {
		return fmt.Errorf("too many plugin settings")
	}
	seen := map[string]bool{}
	for _, f := range m.Settings {
		if !idPattern.MatchString(f.Key) || seen[f.Key] || f.Label == "" || (f.Type != "text" && f.Type != "secret" && f.Type != "boolean" && f.Type != "number") {
			return fmt.Errorf("invalid plugin setting")
		}
		if f.Description != "" && (!utf8.ValidString(f.Description) || utf8.RuneCountInString(f.Description) > 512) {
			return fmt.Errorf("invalid plugin setting description")
		}
		if f.Default != nil {
			switch f.Type {
			case "secret":
				return fmt.Errorf("secret plugin setting cannot define default")
			case "boolean":
				if _, ok := f.Default.(bool); !ok {
					return fmt.Errorf("invalid boolean plugin setting default")
				}
			case "number":
				switch f.Default.(type) {
				case float64, float32, int, int64:
				default:
					return fmt.Errorf("invalid number plugin setting default")
				}
			default:
				text, ok := f.Default.(string)
				if !ok || !utf8.ValidString(text) || len(text) > 4096 {
					return fmt.Errorf("invalid text plugin setting default")
				}
			}
		}
		if len(f.Options) > 0 {
			if f.Type != "text" || len(f.Options) > 32 {
				return fmt.Errorf("invalid plugin setting options")
			}
			optSeen := map[string]bool{}
			for _, opt := range f.Options {
				if opt.Value == "" || opt.Label == "" || !utf8.ValidString(opt.Value) || !utf8.ValidString(opt.Label) || len(opt.Value) > 128 || len(opt.Label) > 256 || optSeen[opt.Value] {
					return fmt.Errorf("invalid plugin setting option")
				}
				optSeen[opt.Value] = true
			}
			if def, ok := f.Default.(string); ok && def != "" && !optSeen[def] {
				return fmt.Errorf("plugin setting default not in options")
			}
		}
		seen[f.Key] = true
	}
	if len(m.Pages) > 16 || len(m.Tasks) > 16 {
		return fmt.Errorf("too many plugin contributions")
	}
	seen = map[string]bool{}
	for _, p := range m.Pages {
		if !idPattern.MatchString(p.ID) || len(p.ID) > 64 || p.Area != "admin.plugins" || p.Label == "" || len(p.Label) > 256 || seen[p.ID] {
			return fmt.Errorf("invalid plugin page")
		}
		seen[p.ID] = true
	}
	seen = map[string]bool{}
	for _, task := range m.Tasks {
		if !idPattern.MatchString(task.ID) || len(task.ID) > 64 || seen[task.ID] {
			return fmt.Errorf("invalid plugin task")
		}
		if _, err := TaskInterval(task.Schedule); err != nil {
			return err
		}
		seen[task.ID] = true
	}
	return nil
}

// TaskInterval accepts an empty manual schedule or a fixed interval.
func TaskInterval(schedule string) (time.Duration, error) {
	if schedule == "" {
		return 0, nil
	}
	if len(schedule) < 8 || schedule[:7] != "@every " {
		return 0, fmt.Errorf("invalid plugin schedule")
	}
	d, err := time.ParseDuration(schedule[7:])
	if err != nil || d < time.Minute || d > 168*time.Hour {
		return 0, fmt.Errorf("plugin interval must be 1m–168h")
	}
	return d, nil
}

// Host is the intentionally narrow surface exposed to a community plugin.
// Authentication, CSRF, permissions and SQL transactions remain owned by the
// application and are never handed to plugin code.
type Host interface {
	Handle(Route) error
	Settings(context.Context, any) error
	Subscribe(string, func(context.Context, Event) error) error
	Page(Page) error
	Task(Task) error
}

// PageDocument is rendered as text by the host. It contains no HTML or scripts.
type PageDocument struct {
	Title    string        `json:"title"`
	Summary  string        `json:"summary"`
	Sections []PageSection `json:"sections"`
}
type PageSection struct {
	Title string     `json:"title"`
	Body  string     `json:"body"`
	Items []PageItem `json:"items"`
}
type PageItem struct {
	Label string `json:"label"`
	Value string `json:"value"`
}
type Page struct {
	ID      string
	Handler func(context.Context, Principal) (PageDocument, error)
}

// Task handlers must honor context cancellation. The host never kills goroutines.
type Task struct {
	ID      string
	Timeout time.Duration
	Handler func(context.Context) error
}

type Plugin interface {
	Manifest() Manifest
	Register(Host) error
}

type SettingOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type SettingField struct {
	Key         string          `json:"key"`
	Label       string          `json:"label"`
	Type        string          `json:"type"`
	Default     any             `json:"default,omitempty"`
	Description string          `json:"description,omitempty"`
	Options     []SettingOption `json:"options,omitempty"`
}
type UserFrontend struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	Description string   `json:"description,omitempty"`
	Slot        string   `json:"slot"`
	Path        string   `json:"path"`
	Kinds       []string `json:"kinds,omitempty"`
}

type ThemeContribution struct {
	ID   string `json:"id"`
	Path string `json:"path"`
}
type HookRequest struct {
	Name      string            `json:"name"`
	Scope     string            `json:"scope"`
	UserID    int64             `json:"userId"`
	Fields    map[string]string `json:"fields,omitempty"`
	Kind      string            `json:"kind,omitempty"`
	Model     string            `json:"model,omitempty"`
	Tags      []string          `json:"tags,omitempty"`
	Width     int               `json:"width,omitempty"`
	Height    int               `json:"height,omitempty"`
	SizeBytes int64             `json:"sizeBytes,omitempty"`
	SHA256    string            `json:"sha256,omitempty"`
	PNGBase64 string            `json:"pngBase64,omitempty"`
}
type HookDecision struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason,omitempty"`
}
type Principal struct {
	ID    int64
	Admin bool
}
type Route struct {
	Method  string
	Path    string
	Access  string
	Handler func(http.ResponseWriter, *http.Request, Principal)
}
type Event struct {
	Name       string
	UserID     int64
	ResourceID string
}
