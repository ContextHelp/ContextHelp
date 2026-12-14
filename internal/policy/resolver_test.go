package policy

import (
	"context"
	"errors"
	"testing"

	"hop.top/kit/go/runtime/bus"
	kitpolicy "hop.top/kit/go/runtime/policy"
	"hop.top/kit/go/runtime/policy/withcel"
)

// adminOnly allows the gated topic only to an admin principal.
const adminOnly = `policies:
  - name: admin-only
    on: kit.runtime.entity.pre_validated
    when: 'principal.role == "admin"'
    effect: allow
    otherwise: deny
`

// decide builds an engine with the instance's principal options and
// fires the gated topic under ctx; nil means allowed.
func decide(ctx context.Context, t *testing.T, refuseEnv bool) error {
	t.Helper()
	cfg, err := kitpolicy.ParseConfig([]byte(adminOnly))
	if err != nil {
		t.Fatal(err)
	}
	eng, err := withcel.New(cfg, principalOptions(refuseEnv)...)
	if err != nil {
		t.Fatalf("engine: %v", err)
	}
	return eng.OnEntityChange(ctx, bus.NewEvent("kit.runtime.entity.pre_validated", "test", map[string]any{}))
}

func denied(err error) bool {
	var d *kitpolicy.PolicyDeniedError
	return errors.As(err, &d)
}

// Private instances take the env principal when the context carries
// none: $KIT_POLICY_ROLE grants the role.
func TestResolverEnvFallbackAllowedOnPrivate(t *testing.T) {
	t.Setenv("KIT_POLICY_ROLE", "admin")
	t.Setenv("USER", "localuser")

	if err := decide(context.Background(), t, false); err != nil {
		t.Fatalf("private instance: env role admin refused: %v", err)
	}
}

// Non-private instances refuse the env fallback: with no context
// principal the caller is anonymous, so a remote caller never inherits
// the daemon operator's $USER or $KIT_POLICY_ROLE identity.
func TestResolverRefusesEnvFallbackOnNonPrivate(t *testing.T) {
	t.Setenv("KIT_POLICY_ROLE", "admin")
	t.Setenv("USER", "localuser")

	if err := decide(context.Background(), t, true); !denied(err) {
		t.Fatalf("non-private instance: env role must be refused, got %v", err)
	}
}

// The authenticated context principal always wins, env refusal or not.
func TestResolverContextPrincipalAlwaysWins(t *testing.T) {
	t.Setenv("KIT_POLICY_ROLE", "admin")
	reader := context.WithValue(context.Background(), kitpolicy.ContextPrincipalKey,
		kitpolicy.Principal{ID: "ops", Role: "reader", Source: "static"})
	admin := context.WithValue(context.Background(), kitpolicy.ContextPrincipalKey,
		kitpolicy.Principal{ID: "ops", Role: "admin", Source: "static"})

	for _, refuseEnv := range []bool{false, true} {
		if err := decide(reader, t, refuseEnv); !denied(err) {
			t.Errorf("refuseEnv=%v: ctx reader allowed over env admin: %v", refuseEnv, err)
		}
		if err := decide(admin, t, refuseEnv); err != nil {
			t.Errorf("refuseEnv=%v: ctx admin refused: %v", refuseEnv, err)
		}
	}
}
