package daemon

import (
	"encoding/json"
	"errors"

	"github.com/NickSpaghetti/open-crank-mcp/internal/block"
)

// Request is one NDJSON line sent from client to daemon.
type Request struct {
	ID     string          `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

// RPCError is a structured error returned in Response.
type RPCError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *RPCError) Error() string {
	return e.Code + ": " + e.Message
}

// Response is one NDJSON line sent from daemon to client in reply to a Request.
type Response struct {
	ID     string          `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *RPCError       `json:"error,omitempty"`
}

// WireMessage is used by the client reader to distinguish a Response (has ID)
// from a server-pushed Event (has Event).
type WireMessage struct {
	ID     string          `json:"id,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *RPCError       `json:"error,omitempty"`
	Event  *block.Event    `json:"event,omitempty"`
}

// SubscribeResult is returned by events.subscribe.
type SubscribeResult struct {
	Seq    uint64               `json:"seq"`
	Blocks []block.BlockSummary `json:"blocks"`
}

func mapError(err error) *RPCError {
	if err == nil {
		return nil
	}
	code := "internal_error"
	switch {
	case errors.Is(err, block.ErrBlockNotFound):
		code = "not_found"
	case errors.Is(err, block.ErrMethodNotFound):
		code = "method_not_found"
	case errors.Is(err, block.ErrBadRequest):
		code = "bad_request"
	case errors.Is(err, block.ErrNoBlocks), errors.Is(err, block.ErrAmbiguousBlock), errors.Is(err, block.ErrNotRunning):
		code = "conflict"
	case errors.Is(err, block.ErrHarness):
		code = "harness_error"
	case errors.Is(err, block.ErrNoSDK):
		code = "no_sdk"
	}
	return &RPCError{Code: code, Message: err.Error()}
}
