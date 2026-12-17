package router

import (
	"errors"
	"net/http"
	"testing"
)

func TestClassifyAgentRegistryError(t *testing.T) {
	cases := []struct {
		name      string
		err       error
		status    int
		message   string
		retryable bool
	}{
		{name: "credential rejection", err: agentRegistryError(http.StatusUnauthorized, "agent_credential_rejected: invalid"), status: http.StatusUnauthorized, message: "agent_credential_rejected: invalid"},
		{name: "retired agent", err: agentRegistryError(http.StatusForbidden, "agent is retired"), status: http.StatusForbidden, message: "agent is retired"},
		{name: "sqlite busy", err: errors.New("database is locked (5) (SQLITE_BUSY)"), status: http.StatusServiceUnavailable, message: "agent registry database is busy; retry heartbeat", retryable: true},
		{name: "unexpected database error", err: errors.New("disk I/O error"), status: http.StatusInternalServerError, message: "agent registry operation failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			statusCode, message, retryable := classifyAgentRegistryError(tc.err)
			if statusCode != tc.status || message != tc.message || retryable != tc.retryable {
				t.Fatalf("classifyAgentRegistryError()=(%d,%q,%v), want (%d,%q,%v)", statusCode, message, retryable, tc.status, tc.message, tc.retryable)
			}
		})
	}
}
