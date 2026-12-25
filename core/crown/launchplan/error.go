package launchplan

import "fmt"

// Code names why a plan was refused. The UI chooses its text by the code; Message is for the log.
type Code string

const (
	// CodeHost: the server address is empty, malformed or can never be a server.
	CodeHost Code = "host"
	// CodePort: the server port is zero.
	CodePort Code = "port"
	// CodeLocalPort: the local listener port is zero; the caller picks the port (no dynamic source here).
	CodeLocalPort Code = "local_port"
	// CodeLoop: the server is the plan's own listener.
	CodeLoop Code = "loop"
	// CodeMethod: the Shadowsocks method is not one the core knows.
	CodeMethod Code = "method"
	// CodePassword: the password is missing or is not a key the method takes.
	CodePassword Code = "password"
	// CodeUnknownType: the type is in no row of the matrix.
	CodeUnknownType Code = "unknown_type"
	// CodeRefused: the matrix keeps the record but does not let it run (custom, extracore, a direct server alone).
	CodeRefused Code = "refused"
	// CodeNotPorted: the matrix allows the type, the Go generator does not build it yet.
	CodeNotPorted Code = "not_ported"
)

// Error is a refused plan. Nothing was generated.
type Error struct {
	Code    Code
	Field   string
	Message string
}

func (e *Error) Error() string {
	if e.Field == "" {
		return fmt.Sprintf("launchplan: %s: %s", e.Code, e.Message)
	}
	return fmt.Sprintf("launchplan: %s (%s): %s", e.Code, e.Field, e.Message)
}

func refuse(code Code, field, format string, args ...any) error {
	return &Error{Code: code, Field: field, Message: fmt.Sprintf(format, args...)}
}
