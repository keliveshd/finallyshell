package ai

import (
	"fmt"
	"strings"
)

// ScopeType is what the assistant can see: the terminal it was opened from, a
// workspace of sessions, or every session the app has.
type ScopeType string

const (
	ScopeTerminal  ScopeType = "terminal"
	ScopeWorkspace ScopeType = "workspace"
	ScopeGlobal    ScopeType = "global"
)

// HostContext is one session as the system prompt describes it, the same shape
// Netcatty gives its prompt: enough for the model to address a host by name and
// to know whether it can reach it.
type HostContext struct {
	SessionID string
	Label     string
	Hostname  string
	Username  string
	OS        string
	Protocol  string
	Connected bool
}

// PromptOptions are the parts a caller supplies; the static rules come from
// DefaultSystemPrompt, which stays first so providers can cache the prefix.
type PromptOptions struct {
	Scope      ScopeType
	ScopeLabel string
	Hosts      []HostContext
	Mode       PermissionMode
	Skills     string
	Plugin     string
}

// BuildSystemPrompt composes the instruction sent as the system prompt: the
// static rules first, then what the assistant may see, then how it may act.
func BuildSystemPrompt(o PromptOptions) string {
	var b strings.Builder
	b.WriteString(DefaultSystemPrompt())

	b.WriteString("\n\n")
	b.WriteString(scopeParagraph(o))

	if hostText := hostParagraph(o.Hosts); hostText != "" {
		b.WriteString("\n\n")
		b.WriteString(hostText)
	}

	if perm := permissionParagraph(o.Mode); perm != "" {
		b.WriteString("\n\n")
		b.WriteString(perm)
	}

	if skills := strings.TrimSpace(o.Skills); skills != "" {
		b.WriteString("\n\nUser-defined skills:\n")
		b.WriteString(skills)
	}
	if plugin := strings.TrimSpace(o.Plugin); plugin != "" {
		b.WriteString("\n\n")
		b.WriteString(plugin)
	}
	return b.String()
}

// scopeParagraph says which sessions the assistant may work with, so a model
// does not try to reach a host the user did not open.
func scopeParagraph(o PromptOptions) string {
	switch o.Scope {
	case ScopeWorkspace:
		label := o.ScopeLabel
		if label == "" {
			label = "the current workspace"
		}
		return fmt.Sprintf("Scope: %s. You may work with the sessions listed below.", label)
	case ScopeGlobal:
		return "Scope: global. You may work with every session listed below."
	default:
		return "Scope: this terminal only. Work with the session listed below."
	}
}

// hostParagraph lists the sessions, one per line, marking the ones that cannot
// be reached: a model must not assume it can run a command on a closed session.
func hostParagraph(hosts []HostContext) string {
	if len(hosts) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Sessions:")
	for _, h := range hosts {
		line := "  - "
		if h.Label != "" {
			line += h.Label
		} else if h.Hostname != "" {
			line += h.Hostname
		} else {
			line += "terminal"
		}
		target := h.Hostname
		if h.Username != "" && target != "" {
			target = h.Username + "@" + target
		}
		if target != "" {
			line += " (" + target + ")"
		}
		if h.Protocol != "" {
			line += ", " + h.Protocol
		}
		if h.OS != "" {
			line += ", " + h.OS
		}
		if !h.Connected {
			line += ", disconnected - do not run commands on it"
		}
		b.WriteString("\n")
		b.WriteString(line)
	}
	return b.String()
}

// permissionParagraph tells the model how its commands will be treated, so it
// explains instead of insisting when the client will hold a command back.
func permissionParagraph(m PermissionMode) string {
	switch m {
	case ModeObserver:
		return "Permission mode: observer. Your commands are shown to the user but never run. Do not claim a command ran; ask the user to switch modes to execute it."
	case ModeConfirm:
		return "Permission mode: confirm. Every command is shown to the user for approval before it runs. Dangerous commands (deleting files, formatting disks, rebooting) are always confirmed; say what they will do."
	case ModeAuto:
		return "Permission mode: auto. Commands run without asking, except dangerous ones, which are always confirmed."
	default:
		return ""
	}
}

// CommandSuggestion is one command the user may run, as the panel shows it.
type CommandSuggestion struct {
	Command string
	Comment string
	Risk    Safety
}
