package stack

import (
	"context"
	"fmt"
	"io"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/topics"
)

// wireAuth sets the stack's authentication pieces for access: the
// chain, keys, session manager and ticket ceremonies of a non-private
// instance (buildAuth), or, on a private one, keys alone, since its
// owner still manages keys and principals over the API ahead of
// promoting it.
func (s *Stack) wireAuth(in Inputs, access string, notes io.Writer) error {
	cfg := in.Config
	if access == config.AccessPrivate {
		s.Keys = authn.NewKeysOver(in.Driver.Auth(), nil)
		return nil
	}
	chain, keys, sessions, err := buildAuth(context.Background(), notes, in.Driver, cfg, access, s.Security)
	if err != nil {
		return err
	}
	s.RouteAuth, s.Keys, s.UISessions = chain, keys, sessions
	if in.Auth != nil {
		s.RouteAuth = in.Auth
	}
	// server.topics: each declared topic is an audience, a share policy
	// and a grant (ADR-089).
	if err := topics.Reconcile(context.Background(), in.Driver.Sharing(), cfg.Server.Topics.Items); err != nil {
		return fmt.Errorf("server.topics: %w", err)
	}
	// Invite and sign-in links need a session to end in and a ceremony
	// server.auth.sign_in allows.
	if sessions != nil && len(cfg.Server.Auth.EffectiveSignIn()) > 0 {
		if s.Tickets, err = authn.NewTickets(in.Driver.Auth(), sessions, nil, authn.WithAudiences(in.Driver.Sharing())); err != nil {
			return err
		}
	}
	return nil
}
