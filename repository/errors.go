package repository

import (
	"errors"
	"strings"

	"gorm.io/gorm"
)

// Sentinel errors returned by repository methods on constraint violations.
// Controllers should map these to 409 Conflict responses.
var (
	ErrNotFound           = gorm.ErrRecordNotFound
	ErrAlreadyFollowing   = errors.New("already following")
	ErrAlreadyRegistered  = errors.New("already registered")
	ErrAlreadyGroupMember = errors.New("sudah menjadi anggota grup ini")
)

// IsNotFound reports whether err represents a missing database record.
func IsNotFound(err error) bool {
	return errors.Is(err, gorm.ErrRecordNotFound)
}

// isDuplicateKeyError reports whether err is a PostgreSQL unique-constraint
// violation. Works for both GORM-wrapped errors and raw pg driver errors.
func isDuplicateKeyError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "duplicate key") ||
		strings.Contains(msg, "unique constraint") ||
		strings.Contains(msg, "uniqueviolation")
}
