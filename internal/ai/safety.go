package ai

import (
	"regexp"
	"strings"
)

// RiskLevel is how dangerous a shell command is.
type RiskLevel int

const (
	RiskSafe RiskLevel = iota
	RiskCaution
	RiskDanger
)

// Safety is the verdict on one command: the level and the reasons.
type Safety struct {
	Level   RiskLevel
	Reasons []string
}

// pattern is one rule: a regexp and what it means.
type pattern struct {
	re    *regexp.Regexp
	level RiskLevel
	why   string
}

// patterns flag commands that destroy data or take a machine down. The
// list is deliberately blunt — it warns, it does not try to be complete.
var patterns = []pattern{
	// Both spellings of a recursive or forced delete: -rf, -fr, --recursive,
	// --force, and a long option with a value (--one-file-system).
	{regexp.MustCompile(`(?i)\brm\b[^|;&]*\s(--(recursive|force|no-preserve-root)\b|-[a-z]*[rf])`), RiskCaution, "recursive or forced delete"},
	{regexp.MustCompile(`(?i)\brm\b[^|;&]*\s(--recursive\b|-[a-z]*r[fr]*[a-z]*)[^|;&]*\s/(\s|$)`), RiskDanger, "deletes the root directory"},
	{regexp.MustCompile(`(?i)\bmkfs(\.\w+)?\b`), RiskDanger, "formats a filesystem"},
	{regexp.MustCompile(`(?i)\bdd\b.*\bof=/dev/(sd|nvme|hd|vd|mmcblk)`), RiskDanger, "overwrites a block device"},
	{regexp.MustCompile(`(?i)>\s*/dev/(sd|nvme|hd|vd|mmcblk)`), RiskDanger, "writes to a block device"},
	{regexp.MustCompile(`(?i)\b(shutdown|poweroff|halt|reboot)\b|init\s+[06]`), RiskDanger, "shuts the machine down or reboots it"},
	{regexp.MustCompile(`:\s*\(\s*\)\s*\{.*\};\s*:`), RiskDanger, "fork bomb"},
	{regexp.MustCompile(`(?i)\b(chmod|chown)\s+-R\s+[0-7a-z:]+\s+/(\s|$)`), RiskDanger, "changes permissions of the whole system"},
	{regexp.MustCompile(`(?i)\b(curl|wget)\b[^|]*\|\s*(sudo\s+)?(ba|z|d)?sh\b`), RiskCaution, "pipes a download straight into a shell"},
	{regexp.MustCompile(`(?i)\b(iptables|nft)\s+(-F|flush)\b|\bufw\s+disable\b`), RiskCaution, "flushes firewall rules"},
	{regexp.MustCompile(`(?i)\bdocker\s+(system|volume|image|container)\s+prune\b`), RiskCaution, "prunes docker data"},
	{regexp.MustCompile(`(?i)\bgit\s+push\b.*(--force|-f)\b`), RiskCaution, "force-pushes history"},
	{regexp.MustCompile(`(?i)\btruncate\s+(-s\s*0\s+)?/(etc|usr|var)/`), RiskDanger, "truncates a system file"},
	{regexp.MustCompile(`(?i)\buserdel\b|\bgroupdel\b`), RiskCaution, "deletes a user or group"},
	{regexp.MustCompile(`(?i)\bmv\s+[^|;]*\s+/dev/null\b`), RiskCaution, "discards a file"},
}

// AnalyzeCommand classifies a shell command.
func AnalyzeCommand(cmd string) Safety {
	s := Safety{Level: RiskSafe}
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" {
		return s
	}
	for _, p := range patterns {
		if p.re.MatchString(trimmed) {
			if p.level > s.Level {
				s.Level = p.level
			}
			s.Reasons = append(s.Reasons, p.why)
		}
	}
	return s
}

// NeedsConfirmation reports whether a command must be confirmed even in
// automatic mode.
func (s Safety) NeedsConfirmation() bool {
	return s.Level == RiskDanger
}
