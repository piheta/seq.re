package tasks

import "time"

// IDLength is longer than the 6-char shorts so task lists are unguessable
// (126 bits) and their keys never collide with other features' keyspace.
const IDLength = 21

type TaskList struct {
	ID            string
	Data          string // opaque JSON doc, or base64 AES-GCM ciphertext when Encrypted
	Encrypted     bool
	Salt          string // base64url PBKDF2 salt, empty when unencrypted
	KDFIterations int    // 0 when unencrypted
	Version       int    // starts at 1, incremented on every successful save
	CreatedAt     time.Time
	UpdatedAt     time.Time
	ExpiresAt     time.Time
}

type CreateTaskListRequest struct {
	Data          string `json:"data" validate:"required,max=262144"` // 256KB max
	Encrypted     bool   `json:"encrypted"`
	Salt          string `json:"salt" validate:"omitempty,max=64"`
	KDFIterations int    `json:"kdfIterations" validate:"omitempty,min=100000,max=5000000"`
}

type SaveTaskListRequest struct {
	Data    string `json:"data" validate:"required,max=262144"`
	Version int    `json:"version" validate:"required,min=1"` // expected current server version
}

type TaskListResponse struct {
	ID            string `json:"id"`
	Data          string `json:"data"`
	Encrypted     bool   `json:"encrypted"`
	Salt          string `json:"salt,omitempty"`
	KDFIterations int    `json:"kdfIterations,omitempty"`
	Version       int    `json:"version"`
	ExpiresAt     string `json:"expiresAt"` // RFC3339, moves out on every save
}

// TaskListMetaResponse is returned by create (with URL) and save (without).
type TaskListMetaResponse struct {
	ID        string `json:"id"`
	URL       string `json:"url,omitempty"`
	Version   int    `json:"version"`
	ExpiresAt string `json:"expiresAt"` // RFC3339, moves out on every save
}
