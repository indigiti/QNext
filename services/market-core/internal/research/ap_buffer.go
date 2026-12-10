package research

import "bytes"

// Both collectors encode and synchronously persist under their own lock.
// JSONLStore.Append does not retain payload bytes and still fsyncs each write.
// Keep only ordinary-sized allocations; a large chain must not pin memory.
func releaseResearchBuffer(buffer *bytes.Buffer) {
	if buffer.Cap() > 512*1024 {
		*buffer = bytes.Buffer{}
		return
	}
	buffer.Reset()
}
