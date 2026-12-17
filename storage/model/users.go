package model

import (
	"time"
)

// User represents an admin user that can access the admin API.
// When no users exist, the admin API is open; when one or more users exist,
// only authenticated users may access it.
type User struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	// Username is unique identifier for login
	Username string `gorm:"size:255;uniqueIndex" json:"username"`
	// PasswordHash stores a PHC-formatted argon2id hash of the user's password
	PasswordHash string `json:"-"`
	// DisplayName is optional, for UI friendliness
	DisplayName string `json:"display_name"`
	// Disabled allows soft-disable of a user without deletion
	Disabled bool `json:"disabled"`
	// Privileges is the serialized privilege list ("name[:ro|rw],...") the
	// user holds. Empty means full admin (legacy).
	Privileges string `gorm:"type:text" json:"privileges"`
}

// UsersStore abstracts CRUD and authentication helpers for admin users.
type UsersStore interface {
	// Count returns the number of users present in the store
	Count() (int64, error)
	// List returns all users (without password hashes)
	List() ([]User, error)
	// Get returns a user by username
	Get(username string) (*User, error)
	// Create creates a user; the implementation must hash the password.
	// privileges, when non-nil, is a validated serialized privilege list to
	// store at creation time (nil stores none, i.e. legacy full admin).
	Create(username, password, displayName string, privileges *string) (*User, error)
	// Update updates username/display name, optionally password, disabled and
	// privileges. A nil pointer leaves the field unchanged; privileges is
	// expected to be a valid serialized privilege list (or empty to clear).
	Update(username string, displayName *string, newPassword *string, disabled *bool, privileges *string) (*User, error)
	// Delete deletes a user by username
	Delete(username string) error
	// Authenticate checks a username/password combo and returns the user
	Authenticate(username, password string) (*User, error)
}
