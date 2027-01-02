package definition

import (
	"log/slog"
	"runtime/debug"
)

// LogFault writes an error of Read, ReadSet, or a Reader into the log when a parser panicked.
// That is a mistake in Bloom or in a library, and the reason that an operator sees does not
// show it. The value of the panic is left out, because it can have a part of a page or of a
// secret in it.
func LogFault(logger *slog.Logger, definitionID string, problem *Error) {
	if problem == nil || problem.stack == nil {
		return
	}
	logger.Error("a parser of definitions or answers panicked", "definition", definitionID, "stack", string(problem.stack))
}

// recovered is deferred. The parsers are from outside, and the input is hostile. A panic in
// one of them must refuse this file or answer and not stop Bloom.
func recovered(err *error, text string) {
	if recover() != nil {
		*err = &Error{Text: text, stack: debug.Stack()}
	}
}
