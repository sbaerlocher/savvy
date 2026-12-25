package services

import "time"

// SetOAuthClock replaces the OAuth service's clock in tests of package services_test.
func SetOAuthClock(s OAuthServiceInterface, now func() time.Time) {
	s.(*OAuthService).now = now
}
