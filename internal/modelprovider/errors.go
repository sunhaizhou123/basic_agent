package modelprovider

import (
	"context"
	"errors"
	"fmt"
)

// ErrorCode is a stable, provider-independent error category.
type ErrorCode string

const (
	ErrorCodeInvalidRequest   ErrorCode = "invalid_request"
	ErrorCodeInvalidResponse  ErrorCode = "invalid_response"
	ErrorCodeCanceled         ErrorCode = "canceled"
	ErrorCodeDeadlineExceeded ErrorCode = "deadline_exceeded"
	ErrorCodeUpstream         ErrorCode = "upstream_error"
	ErrorCodeScriptExhausted  ErrorCode = "script_exhausted"
)

// ProviderError is the normalized model-provider error. Cause is retained for
// errors.Is/errors.As without exposing SDK-specific types in runtime APIs.
type ProviderError struct {
	Code      ErrorCode
	Provider  string
	Operation string
	Message   string
	Retryable bool
	Cause     error
}

func (e *ProviderError) Error() string {
	if e == nil {
		return "<nil>"
	}

	prefix := e.Provider
	if e.Operation != "" {
		if prefix != "" {
			prefix += "."
		}
		prefix += e.Operation
	}
	if prefix == "" {
		prefix = "model provider"
	}

	message := e.Message
	if message == "" {
		message = string(e.Code)
	}
	return fmt.Sprintf("%s: %s", prefix, message)
}

func (e *ProviderError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

func normalizeError(provider, operation string, err error) error {
	if err == nil {
		return nil
	}

	var providerErr *ProviderError
	if errors.As(err, &providerErr) {
		return err
	}

	code := ErrorCodeUpstream
	retryable := false
	switch {
	case errors.Is(err, context.Canceled):
		code = ErrorCodeCanceled
	case errors.Is(err, context.DeadlineExceeded):
		code = ErrorCodeDeadlineExceeded
		retryable = true
	}

	return &ProviderError{
		Code:      code,
		Provider:  provider,
		Operation: operation,
		Message:   err.Error(),
		Retryable: retryable,
		Cause:     err,
	}
}

func newBoundaryError(code ErrorCode, provider, operation, message string, cause error) error {
	return &ProviderError{
		Code:      code,
		Provider:  provider,
		Operation: operation,
		Message:   message,
		Retryable: false,
		Cause:     cause,
	}
}
