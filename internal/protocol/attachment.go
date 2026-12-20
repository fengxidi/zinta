package protocol

// Attachment describes one local file explicitly attached to a chat turn.
// Paths are resolved on the runner host; remote runners must be able to read
// the same path or the user should attach a file from a shared location.
type Attachment struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Kind     string `json:"kind,omitempty"` // image | file
	MimeType string `json:"mimeType,omitempty"`
	Size     int64  `json:"size,omitempty"`
}
