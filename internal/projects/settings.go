package projects

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Caps for what a person types in a project's settings, in characters
// (runes), the same unit the settings dialog counts.
const (
	MaxNameChars         = 80
	MaxBriefChars        = 8000
	MaxInstructionsChars = 16000
)

// Patch is a change to a project's settings. A nil field is left as it is;
// an empty model or effort goes back to Claude Code's default.
type Patch struct {
	Name               *string `json:"name"`
	Brief              *string `json:"brief"`
	Instructions       *string `json:"instructions"`
	OrchestratorModel  *string `json:"orchestratorModel"`
	OrchestratorEffort *string `json:"orchestratorEffort"`
	ThreadModel        *string `json:"threadModel"`
	ThreadEffort       *string `json:"threadEffort"`
	Icon               *string `json:"icon"`
}

// ValidateClaude checks a model and effort for a Claude Code agent: the
// orchestrator, and the Claude threads a project's defaults apply to.
func ValidateClaude(model, effort string) error {
	if model != "" && !ClaudeModels[model] {
		return fmt.Errorf("unknown Claude model %q", model)
	}
	if effort != "" && !Efforts[effort] {
		return fmt.Errorf("unknown effort %q", effort)
	}
	return nil
}

func tooLong(what, s string, limit int) error {
	if n := utf8.RuneCountInString(s); n > limit {
		return fmt.Errorf("the %s is %d characters; the limit is %d", what, n, limit)
	}
	return nil
}

func or(s *string, fallback string) string {
	if s == nil {
		return fallback
	}
	return *s
}

// Check validates a patch before anything is saved, so a bad field changes
// nothing.
func (c Patch) Check() error {
	if c.Name != nil {
		name := strings.TrimSpace(*c.Name)
		if name == "" {
			return errors.New("a project needs a name")
		}
		if err := tooLong("name", name, MaxNameChars); err != nil {
			return err
		}
	}
	if c.Brief != nil {
		if err := tooLong("brief", *c.Brief, MaxBriefChars); err != nil {
			return err
		}
	}
	if c.Instructions != nil {
		if err := tooLong("project instructions", *c.Instructions, MaxInstructionsChars); err != nil {
			return err
		}
	}
	if err := CheckIcon(or(c.Icon, "")); err != nil {
		return err
	}
	if err := ValidateClaude(or(c.OrchestratorModel, ""), or(c.OrchestratorEffort, "")); err != nil {
		return fmt.Errorf("orchestrator: %w", err)
	}
	if err := ValidateClaude(or(c.ThreadModel, ""), or(c.ThreadEffort, "")); err != nil {
		return fmt.Errorf("threads: %w", err)
	}
	return nil
}

// Apply returns p with the patch's name and model choices, and the names of
// the fields that changed. The brief and instructions are files; the caller
// saves those. The first rename keeps the old name as the session name.
func (c Patch) Apply(p Project) (Project, []string) {
	var changed []string
	if c.Name != nil {
		if name := strings.TrimSpace(*c.Name); name != p.Name {
			if p.SessionName == "" {
				p.SessionName = p.Name
			}
			p.Name = name
			changed = append(changed, "name")
		}
	}
	set := func(field string, dst *string, v *string) {
		if v != nil && *v != *dst {
			*dst = *v
			changed = append(changed, field)
		}
	}
	set("orchestratorModel", &p.OrchestratorModel, c.OrchestratorModel)
	set("orchestratorEffort", &p.OrchestratorEffort, c.OrchestratorEffort)
	set("threadModel", &p.ThreadModel, c.ThreadModel)
	set("threadEffort", &p.ThreadEffort, c.ThreadEffort)
	set("icon", &p.Icon, c.Icon)
	return p, changed
}
