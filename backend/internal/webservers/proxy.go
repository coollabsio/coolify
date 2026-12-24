package webservers

import "app/internal/webauth"

// PendingProxyConfiguration is hasPendingProxyConfiguration().
func (s *Server) PendingProxyConfiguration() bool { return s.pendingProxyConfiguration() }

// RequestsP384 is proxyRequestsP384Certificates(). It is nil when the configuration does not tell it.
func (s *Server) RequestsP384() any {
	if requested, known := s.p384Certificates(); known {
		return requested
	}
	return nil
}

// Own is Server::ownedByCurrentTeam()->get(): the servers of the current team in the order of their name.
func Own(c *webauth.Context) ([]*Server, error) { return teamServers(c) }
