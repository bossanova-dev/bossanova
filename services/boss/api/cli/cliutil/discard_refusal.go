package cliutil

import "github.com/recurser/bossalib/archiverefusal"

// discardRefused is the daemon's refusal to delete files, with what to do
// about it. It keeps the cause, so --json reports the daemon's code.
type discardRefused struct {
	message string
	cause   error
}

func (e discardRefused) Error() string      { return e.message }
func (e discardRefused) RPCMessage() string { return e.message }
func (e discardRefused) Unwrap() error      { return e.cause }

// DiscardRefusal is what a command reports when the daemon refused it for the
// files it would delete; ok is false for any other error. subject says what did
// not happen, toDelete what consenting does, and retry is the command without
// --discard-files.
func DiscardRefusal(err error, subject, toDelete, retry string, isAgent bool) (refused error, ok bool) {
	_, sentence, ok := archiverefusal.From(err)
	if !ok {
		return nil, false
	}
	next := "Copy or commit anything you want to keep. " + toDelete + ", run: " + retry + " --discard-files"
	if isAgent {
		// An agent is not handed the delete command: consenting is the user's.
		next = "Commit or copy anything that matters, then run: " + retry +
			". Use --discard-files only after the user has agreed to delete what is left."
	}
	return discardRefused{message: subject + ". " + sentence + " " + next, cause: err}, true
}
