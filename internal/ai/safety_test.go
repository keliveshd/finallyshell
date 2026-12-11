package ai

import "testing"

// A recursive delete is flagged in both spellings: the short options and
// the GNU long ones, which the first rule alone missed.
func TestSafetyDeleteLongOptions(t *testing.T) {
	for _, cmd := range []string{
		"rm -rf /var/tmp/x",
		"rm -fr build",
		"rm --recursive build",
		"rm --force notes.txt",
		"rm --recursive --force /srv/app",
		"sudo rm --no-preserve-root -rf /",
	} {
		// Caution is what a recursive delete is: it asks in confirm mode,
		// and is printed with its warning in auto mode.
		if got := AnalyzeCommand(cmd); got.Level < RiskCaution {
			t.Fatalf("%q is treated as safe: %v", cmd, got)
		}
	}
	// A plain delete stays safe: the rule is for the recursive and forced
	// ones, not for removing one file by name.
	if got := AnalyzeCommand("rm notes.txt"); got.Level >= RiskCaution {
		t.Fatalf("a plain rm asks for confirmation: %v", got)
	}
}
