package core

import (
	"regexp"
	"strings"
)

// memoryLimit is how much of the last answer a prompt carries.
const memoryLimit = 4000

// MemoryPrompt is an AI column's prompt for a cell it has filled before, when it remembers: the
// rendered prompt, what it found last time and when (at, an ISO time; may be empty), and how to
// answer when nothing changed.
func MemoryPrompt(prompt, previous, at string) string {
	if r := []rune(previous); len(r) > memoryLimit {
		previous = string(r[:memoryLimit]) + "… (earlier)"
	}
	when := ""
	if len(at) >= 10 {
		when = " (" + at[:10] + ")"
	}
	return prompt + "\n\nWhat you found when you last researched this" + when + ":\n" + previous +
		"\n\nResearch it again. If nothing that matters has changed, answer with exactly: NO CHANGE\n" +
		"Otherwise give your full updated answer, starting with what changed."
}

var noChange = regexp.MustCompile(`(?i)^no change\.?$`)

// IsNoChange is whether a remembering AI column found nothing new.
func IsNoChange(answer string) bool { return noChange.MatchString(strings.TrimSpace(answer)) }
