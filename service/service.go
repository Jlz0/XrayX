// Package service defines the lifecycle contract shared by every XrayX service.
package service

// Service is a component that can be started and stopped.
//
// Contract:
//   - Start either succeeds completely or releases everything it acquired
//     before returning the error, so callers never have to guess how far it got;
//   - Close is idempotent and releases every resource Start acquired, which is
//     what makes a failed hot reload roll back safely.
//
// The previous definition embedded a redundant "Restart" interface that only
// repeated Start/Close; it added no capability and has been removed.
type Service interface {
	Start() error
	Close() error
}
