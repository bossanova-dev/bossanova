package acpagents

import (
	"errors"
	"fmt"
	"strings"
)

// Refusal is an error in words for the person: what is wrong, and what they can
// do about it. It never holds a path or anything else about the machine,
// because the hosted service relays it.
type Refusal struct{ words string }

func (r *Refusal) Error() string { return r.words }

func refusef(format string, args ...any) error {
	return &Refusal{words: fmt.Sprintf(format, args...)}
}

// failureWords is what a person reads when an install failed.
func failureWords(err error) string {
	var refusal *Refusal
	switch {
	case errors.As(err, &refusal):
		return refusal.words
	case errors.Is(err, errNoRunner) && strings.HasSuffix(err.Error(), "uvx"):
		return "It needs uv, which this machine doesn’t have. Install uv there, then try again."
	case errors.Is(err, errNoRunner):
		return "It needs Node.js, which this machine doesn’t have. Install Node.js there, then try again."
	case errors.Is(err, errChecksumMismatch):
		return "The download didn’t match the registry’s checksum, so it was thrown away."
	case errors.Is(err, errDownload):
		return "The download stopped. Check the machine’s connection, then try again."
	case errors.Is(err, errNoChecksum):
		return "The registry gives no checksum for it, so it can only be added by its command."
	case errors.Is(err, errNotForPlatform):
		return "The registry has no version for this machine."
	default:
		return "It couldn’t be installed. The machine’s log says why."
	}
}

// splitCommand splits a command line into words as a shell would, with quotes
// and backslashes and nothing else: no variables, globs or pipes.
func splitCommand(line string) ([]string, error) {
	var words []string
	var word strings.Builder
	var quote rune
	inWord, escaped := false, false
	for _, r := range line {
		switch {
		case escaped:
			word.WriteRune(r)
			escaped = false
		case r == '\\' && quote != '\'':
			escaped, inWord = true, true
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case r == '\'' || r == '"':
			quote, inWord = r, true
		case r == ' ' || r == '\t' || r == '\n':
			if inWord {
				words = append(words, word.String())
				word.Reset()
				inWord = false
			}
		default:
			word.WriteRune(r)
			inWord = true
		}
	}
	if quote != 0 || escaped {
		return nil, refusef("The command has a quote or backslash with nothing after it.")
	}
	if inWord {
		words = append(words, word.String())
	}
	if len(words) == 0 || words[0] == "" {
		return nil, refusef("Enter the command that starts the agent.")
	}
	return words, nil
}
