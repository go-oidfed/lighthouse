package model

import (
	"fmt"
)

// NotFoundError is an error signaling that something was not found in the
// database
type NotFoundError string

// Error implements the error interface
func (e NotFoundError) Error() string {
	return string(e)
}

// NotFoundErrorFmt returns a NotFoundError from the passed format string and parameters
func NotFoundErrorFmt(format string, params ...any) NotFoundError {
	return NotFoundError(fmt.Sprintf(format, params...))
}

// AlreadyExistsError signals a uniqueness/conflict violation
type AlreadyExistsError string

func (e AlreadyExistsError) Error() string { return string(e) }

func AlreadyExistsErrorFmt(format string, params ...any) AlreadyExistsError {
	return AlreadyExistsError(fmt.Sprintf(format, params...))
}

// ValidationError signals invalid input data
type ValidationError string

func (e ValidationError) Error() string { return string(e) }

func ValidationErrorFmt(format string, params ...any) ValidationError {
	return ValidationError(fmt.Sprintf(format, params...))
}

// StatusConflictError signals a compare-and-swap mismatch: an operation
// required a resource to be in an expected status but it was not.
type StatusConflictError string

func (e StatusConflictError) Error() string { return string(e) }

func StatusConflictErrorFmt(format string, params ...any) StatusConflictError {
	return StatusConflictError(fmt.Sprintf(format, params...))
}
