// What the tests outside the package (service_test.go) need from inside it.
// Issue: DEV-Johnstocker/chatwoot#1
package people

import (
	"context"
	"time"
)

const BackupCodeCount = backupCodeCount

// SetHashers replaces the password hash: a real one takes too long to run many
// of them. A nil function means the real one.
func (s *Service) SetHashers(hash func(context.Context, string) (string, error), check func(context.Context, string, string) (bool, error)) {
	s.hashPassword, s.checkPassword = hash, check
}

// Period is the window of the hourly counts.
func (s *Service) Period() time.Duration { return s.limits().Period }
