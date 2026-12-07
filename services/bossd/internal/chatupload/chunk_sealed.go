package chatupload

// Chunk writes one in-order slice and reports the running byte total. The
// caller must only acknowledge after this returns nil — the write has
// already reached the file handle at that point.
func (m *Manager) Chunk(attachID, uploadID string, seq uint64, data []byte) (uint64, error) {
	return m.chunk(attachID, uploadID, seq, data, 0)
}

// ChunkSealed checks the authenticated file size against the relay's declaration
// under the same lock as the write, so a forged declaration cannot permit truncation.
func (m *Manager) ChunkSealed(attachID, uploadID string, seq uint64, data []byte, sizeBytes uint64) (uint64, error) {
	if sizeBytes == 0 {
		m.Cancel(attachID, uploadID)
		return 0, permanent("upload: invalid authenticated size")
	}
	return m.chunk(attachID, uploadID, seq, data, sizeBytes)
}
