package service

import "errors"

// Typed sentinel errors mapped via errors.Is in controllers and central errorHandler (M-5).
var (
	ErrForbidden        = errors.New("akses ditolak")
	ErrNotFound         = errors.New("data tidak ditemukan")
	ErrConflict         = errors.New("konflik data")
	ErrBadRequest       = errors.New("permintaan tidak valid")
	ErrNoFieldsToUpdate = &sentinelMessageError{
		sentinel: ErrBadRequest,
		msg:      "tidak ada field yang diberikan untuk diupdate",
	}
)

type sentinelMessageError struct {
	sentinel error
	msg      string
}

func (e *sentinelMessageError) Error() string { return e.msg }
func (e *sentinelMessageError) Unwrap() error { return e.sentinel }

// ForbiddenError returns an error matching errors.Is(err, ErrForbidden) while
// preserving the caller's exact user-facing message.
func ForbiddenError(msg string) error {
	if msg == "" || msg == ErrForbidden.Error() {
		return ErrForbidden
	}
	return &sentinelMessageError{sentinel: ErrForbidden, msg: msg}
}

// NotFoundError returns an error matching errors.Is(err, ErrNotFound) while
// preserving the caller's exact user-facing message.
func NotFoundError(msg string) error {
	if msg == "" || msg == ErrNotFound.Error() {
		return ErrNotFound
	}
	return &sentinelMessageError{sentinel: ErrNotFound, msg: msg}
}

// ConflictError returns an error matching errors.Is(err, ErrConflict) while
// preserving the caller's exact user-facing message.
func ConflictError(msg string) error {
	if msg == "" || msg == ErrConflict.Error() {
		return ErrConflict
	}
	return &sentinelMessageError{sentinel: ErrConflict, msg: msg}
}

// BadRequestError returns an error matching errors.Is(err, ErrBadRequest) while
// preserving the caller's exact user-facing message.
func BadRequestError(msg string) error {
	if msg == "" || msg == ErrBadRequest.Error() {
		return ErrBadRequest
	}
	return &sentinelMessageError{sentinel: ErrBadRequest, msg: msg}
}
