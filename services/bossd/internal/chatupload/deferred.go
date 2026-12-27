package chatupload

import (
	"os"
	"time"

	"github.com/recurser/bossd/internal/domain"
)

// deferredUpload is a finished file waiting for its chat's send.
type deferredUpload struct {
	path string
	// name is the file name the client uploaded, for display only.
	name       string
	finishedAt time.Time
}

func deferredKey(chatID, uploaderID, uploadID string) string {
	return chatID + "\x00" + uploaderID + "\x00" + uploadID
}

// FinishDeferred syncs and closes the file like Finish but prefills nothing.
// The file waits under (chat, uploader, upload id) until Attachments resolves
// it for that uploader's send. A second finished upload under the same key is
// refused and its file removed, so an id always names one file. An empty
// uploader is refused: a file nobody owns could never be sent.
//
// Callers that reach FinishDeferred from a wire frame MUST have claimed the
// upload with ClaimFinish first.
func (m *Manager) FinishDeferred(attachID, uploadID, uploaderID string) error {
	if uploaderID == "" {
		m.Cancel(attachID, uploadID)
		return permanent("upload: no uploader for this attach")
	}
	name := m.displayName(attachID, uploadID)
	path, chatID, err := m.complete(attachID, uploadID)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	k := deferredKey(chatID, uploaderID, uploadID)
	if _, exists := m.deferred[k]; exists {
		_ = os.Remove(path)
		return permanent("upload: duplicate upload_id")
	}
	m.deferred[k] = deferredUpload{path: path, name: name, finishedAt: m.now()}
	return nil
}

// Attachments resolves the deferred uploads one user's send names, in order,
// to their absolute paths. The whole set fails when any id is unknown,
// belongs to another chat or another user, has outlived the stale TTL, has
// lost its file, or is named twice, so a send never types some of its files
// and drops the rest. It consumes nothing: ReleaseAttachments does that once
// the send landed.
func (m *Manager) Attachments(chatID, uploaderID string, uploadIDs []string) ([]string, error) {
	files, err := m.resolve(chatID, uploaderID, uploadIDs, false)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(files))
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	return paths, nil
}

func (m *Manager) resolve(chatID, uploaderID string, uploadIDs []string, isTaken bool) ([]domain.HeldAttachment, error) {
	if len(uploadIDs) > MaxAttachmentsPerSend {
		return nil, permanent("attachment: at most %d files per message", MaxAttachmentsPerSend)
	}
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	files := make([]domain.HeldAttachment, 0, len(uploadIDs))
	named := make(map[string]struct{}, len(uploadIDs))
	for _, id := range uploadIDs {
		if _, twice := named[id]; twice {
			return nil, permanent("attachment %q is named twice", id)
		}
		named[id] = struct{}{}
		up, ok := m.deferred[deferredKey(chatID, uploaderID, id)]
		if !ok || now.Sub(up.finishedAt) > m.ttl {
			return nil, permanent("attachment %q is unknown or expired; upload the file again", id)
		}
		if _, err := os.Lstat(up.path); err != nil {
			return nil, permanent("attachment %q is unknown or expired; upload the file again", id)
		}
		files = append(files, domain.HeldAttachment{UploadID: id, Name: up.name, Path: up.path})
	}
	if isTaken {
		for _, id := range uploadIDs {
			delete(m.deferred, deferredKey(chatID, uploaderID, id))
		}
	}
	return files, nil
}

// ReleaseAttachments forgets deferred uploads a send delivered. The files
// stay on disk for the agent to read; the janitor removes them at the stale
// TTL like any delivered upload.
func (m *Manager) ReleaseAttachments(chatID, uploaderID string, uploadIDs []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range uploadIDs {
		delete(m.deferred, deferredKey(chatID, uploaderID, id))
	}
}

// WithHeldFiles names the files of replies the daemon still holds for a chat.
// The janitor keeps them past the stale TTL: a reply can wait on a prompt for
// longer than that. While the list cannot be read, it removes no finished file.
func WithHeldFiles(list func() ([]string, error)) Option {
	return func(m *Manager) { m.heldFiles = list }
}

func (m *Manager) heldPaths() (paths []string, known bool) {
	if m.heldFiles == nil {
		return nil, true
	}
	paths, err := m.heldFiles()
	return paths, err == nil
}

// AttachmentsToHold is Attachments for a reply that will be typed later: it
// also returns what a client shows for each file, starts its stale TTL again,
// so the janitor cannot remove one before the reply is recorded, and takes the
// ids. Only RestoreHeld makes them sendable again, so a withdrawal that
// overtakes the send which held them loses none.
func (m *Manager) AttachmentsToHold(chatID, uploaderID string, uploadIDs []string) ([]domain.HeldAttachment, error) {
	files, err := m.resolve(chatID, uploaderID, uploadIDs, true)
	if err != nil {
		return nil, err
	}
	if err := m.RefreshHeld(files); err != nil {
		m.RestoreHeld(chatID, uploaderID, files)
		return nil, err
	}
	return files, nil
}

// RefreshHeld checks that a held reply's files are all still on disk and
// starts their stale TTL again, so the agent has the usual time to read them
// after a late delivery.
func (m *Manager) RefreshHeld(files []domain.HeldAttachment) error {
	now := m.now()
	for _, f := range files {
		if err := os.Chtimes(f.Path, now, now); err != nil {
			return permanent("attachment %q is no longer on this computer", f.Name)
		}
	}
	return nil
}

// RestoreHeld makes a withdrawn reply's files sendable again under their
// upload ids and returns the ones that still exist.
func (m *Manager) RestoreHeld(chatID, uploaderID string, files []domain.HeldAttachment) []domain.HeldAttachment {
	var restored []domain.HeldAttachment
	for _, f := range files {
		if m.RefreshHeld([]domain.HeldAttachment{f}) != nil {
			continue
		}
		m.mu.Lock()
		m.deferred[deferredKey(chatID, uploaderID, f.UploadID)] = deferredUpload{path: f.Path, name: f.Name, finishedAt: m.now()}
		m.mu.Unlock()
		restored = append(restored, f)
	}
	return restored
}

func (m *Manager) displayName(attachID, uploadID string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if up, ok := m.uploads[key(attachID, uploadID)]; ok {
		return up.name
	}
	return ""
}
