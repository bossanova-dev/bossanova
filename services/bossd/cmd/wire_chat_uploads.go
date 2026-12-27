package main

import (
	"context"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/recurser/bossd/internal/chatupload"
)

func (w *daemonWiring) wireChatUploads() {
	var (
		chatUploadErr error
	)
	// --- BOS-661 chat file uploads ---
	//
	// The manager owns the daemon-local upload directory (0700, 0600 files
	// inside) and the streamed writes the TerminalStream feeds it. It is
	// built here, before the upstream block, for two reasons: the terminal
	// stream client below takes it as a dependency, and the stale-file
	// janitor must run even on a daemon with no upstream configured, so a
	// directory left behind by a previous run is still swept.
	//
	// Fail-soft: an unusable upload directory disables uploads (every
	// upload frame is answered with a permanent "not supported" result)
	// rather than refusing to start the daemon over an optional feature.
	w.chatUploads = &chatUploadSender{}
	// Reclaim the pre-move upload directory. Nothing sweeps it now that the
	// manager points at the system temp dir, so without this the files a
	// previous daemon left under the app data dir — inside the user's checkout,
	// on a dev-mode layout — would sit there forever.
	if legacyErr := removeLegacyChatUploadDir(w.appDataDir); legacyErr != nil {
		// Refusal-neutral: the reclaim can decline to touch anything at all
		// (a symlink or non-directory at that path), so this must not assert
		// a partial removal that never happened.
		log.Warn().Err(legacyErr).Msg("legacy chat upload directory not reclaimed")
	}
	w.chatUploadMgr, chatUploadErr = chatupload.NewManager(chatUploadDir(), w.chatUploads, chatupload.WithHeldFiles(w.heldReplyFiles))
	if chatUploadErr != nil {
		log.Warn().Err(chatUploadErr).Msg("chat file uploads disabled: upload directory unavailable")
		w.chatUploadMgr = nil
	}
	// Converted explicitly rather than assigned: handing the terminal
	// stream client a typed-nil *chatupload.Manager would read as a
	// non-nil interface at its `uploads == nil` guard and panic on the
	// first upload frame.

	if w.chatUploadMgr != nil {
		w.chatUploadManager = w.chatUploadMgr
	}

}

// undeliveredFilesTTL is how long a reply that failed or could not be confirmed
// keeps its files, for a person to take back and send again.
const undeliveredFilesTTL = 7 * 24 * time.Hour

const undeliveredFilesNotice = ". Its files were removed after 7 days"

// heldReplyFiles lists the files of every reply the daemon still holds, less
// those it holds no longer for a reply that was never delivered.
func (w *daemonWiring) heldReplyFiles() ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := w.heldReplies.MarkFilesExpired(ctx, time.Now().Add(-undeliveredFilesTTL), undeliveredFilesNotice); err != nil {
		return nil, err
	}
	return w.heldReplies.ListFilePaths(ctx)
}
