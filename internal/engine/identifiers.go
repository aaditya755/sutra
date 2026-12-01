package engine

import (
	"strings"
	"unicode/utf8"
)

// MaxIndexedIdentifierBytes leaves room for composite B-tree keys.
const MaxIndexedIdentifierBytes = 512

func ValidateIndexedIdentifier(field, value string) error {
	if len(value) > MaxIndexedIdentifierBytes || !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
		return errf(CodeBadRequest, "%s must be valid UTF-8 without NUL and at most %d bytes", field, MaxIndexedIdentifierBytes)
	}
	return nil
}

func validateWorkflowIdentifiers(id, workflowType, queue, requestID, concurrencyKey string) error {
	for _, field := range [...]struct{ name, value string }{
		{"workflow_id", id}, {"workflow_type", workflowType}, {"queue", queue},
		{"request_id", requestID}, {"concurrency_key", concurrencyKey},
	} {
		if err := ValidateIndexedIdentifier(field.name, field.value); err != nil {
			return err
		}
	}
	return nil
}
