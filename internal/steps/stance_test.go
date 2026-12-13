//go:build unix

package steps_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// stancedDraft is a draft carrying the owner's stance, its history and
// a version.
func stancedDraft() *storage.KnowledgeObject {
	d := draft()
	d.Stance = storage.StancePtr(storage.StanceLeanDisagree)
	d.StanceHistory = []storage.StanceChange{{
		Next:      storage.StancePtr(storage.StanceLeanDisagree),
		ChangedAt: time.Date(2026, 10, 14, 9, 0, 0, 0, time.UTC),
		Principal: "owner-history-canary",
	}}
	d.Version = 7
	return d
}

func assertOwnerPrivateKept(t *testing.T, in, out *storage.KnowledgeObject) {
	t.Helper()
	assert.Equal(t, in.Stance, out.Stance)
	assert.Equal(t, in.StanceHistory, out.StanceHistory)
	assert.Equal(t, in.Version, out.Version)
}

// Owner-private data does not leave the process: the step's stdin
// carries no stance, no history and no version.
func TestExternalStepInputOmitsOwnerPrivate(t *testing.T) {
	f := newFixture(t)
	script := `in=$(cat)
leak=none
for k in '"stance"' '"stance_history"' '"version"' 'lean-disagree' 'owner-history-canary'; do
  case "$in" in *"$k"*) leak="$k";; esac
done
leak=$(printf '%s' "$leak" | tr -d '"')
printf '{"object":{"metadata":{"leak":"%s"}}}' "$leak"`
	f.install(t, "probe", skill("probe"), script)
	in := stancedDraft()
	out, err := f.step(t, config.StepInsert{Step: "probe"}).Run(context.Background(), in)
	require.NoError(t, err)
	assert.Equal(t, "none", out.Metadata["leak"])
	assertOwnerPrivateKept(t, in, out)
}

// A step echoing what it received keeps the owner's stance, history and
// version on the object.
func TestExternalStepEchoKeepsOwnerPrivate(t *testing.T) {
	f := newFixture(t)
	f.install(t, "echo", skill("echo"), `{ read -r o; printf '{"object":%s}' "$o"; }`)
	in := stancedDraft()
	out, err := f.step(t, config.StepInsert{Step: "echo"}).Run(context.Background(), in)
	require.NoError(t, err)
	assertOwnerPrivateKept(t, in, out)
}

// A step writing the zero values it saw (null stance, no history,
// version 0) changes nothing: read-only fields compare against the
// object as the step received it.
func TestExternalStepZeroOwnerPrivatePasses(t *testing.T) {
	f := newFixture(t)
	f.install(t, "zero", skill("zero"), emit(`{"object":{"stance":null,"stance_history":null,"version":0}}`))
	in := stancedDraft()
	out, err := f.step(t, config.StepInsert{Step: "zero"}).Run(context.Background(), in)
	require.NoError(t, err)
	assertOwnerPrivateKept(t, in, out)
}

// A step cannot set a stance: it is read-only for steps.
func TestExternalStepCannotSetStance(t *testing.T) {
	f := newFixture(t)
	f.install(t, "setter", skill("setter"), emit(`{"object":{"stance":"agree"}}`))
	_, err := f.step(t, config.StepInsert{Step: "setter"}).Run(context.Background(), stancedDraft())
	require.Error(t, err)
	assert.Contains(t, err.Error(), `field "stance" is read-only`)
}
