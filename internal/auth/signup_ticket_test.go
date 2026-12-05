package auth_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func TestTickets_InviteIntoSeveralAudiences(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	owner := f.principalOf(f.ownerKey)
	a := &storage.Audience{Name: "topic-a"}
	b := &storage.Audience{Name: "topic-b"}
	require.NoError(t, f.drv.Sharing().Audiences().Create(ctx, a))
	require.NoError(t, f.drv.Sharing().Audiences().Create(ctx, b))
	tk, err := auth.NewTickets(f.drv.Auth(), f.sessions, f.clock.now, auth.WithAudiences(f.drv.Sharing()))
	require.NoError(t, err)

	_, err = tk.MintInvite(ctx, owner, auth.Invite{DisplayName: "R", AudienceIDs: []string{a.ID, "aud_missing"}})
	assert.ErrorIs(t, err, storage.ErrNotFound)

	issued, err := tk.MintInvite(ctx, owner, auth.Invite{DisplayName: "R", AudienceIDs: []string{a.ID, b.ID}})
	require.NoError(t, err)
	m, err := tk.RedeemInvite(ctx, issued.Secret, browser)
	require.NoError(t, err)
	got, err := f.drv.Sharing().Audiences().ListMemberships(ctx, m.Principal.ID, f.clock.now())
	require.NoError(t, err)
	assert.Len(t, got, 2)
}

func (f *fixture) signupTickets() *auth.SignupTickets {
	return auth.NewSignupTickets(f.drv.Auth().KV(), f.clock.now)
}

func TestSignupTicket_MultiUseUntilCapped(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	st := f.signupTickets()

	secret, tk, err := st.Mint(ctx, auth.SignupMint{Group: "blog", Topics: []string{"a", "b"}, Approval: "auto", MaxPending: 2})
	require.NoError(t, err)
	assert.Len(t, secret, 43)
	assert.Equal(t, []string{"a", "b"}, tk.Topics)
	assert.NotEmpty(t, tk.ID)

	var holds []auth.Hold
	for range 2 {
		got, h, err := st.Reserve(ctx, secret, time.Hour)
		require.NoError(t, err)
		assert.Equal(t, tk.ID, got.ID)
		holds = append(holds, h)
	}
	_, _, err = st.Reserve(ctx, secret, time.Hour)
	assert.ErrorIs(t, err, auth.ErrSignupTicketFull, "pending cap")

	// Releasing a hold (verification mail never sent) frees a slot.
	require.NoError(t, st.Release(ctx, holds[0]))
	_, _, err = st.Reserve(ctx, secret, time.Hour)
	require.NoError(t, err)

	// Holds lapse with the verification window.
	_, _, err = st.Reserve(ctx, secret, time.Hour)
	assert.ErrorIs(t, err, auth.ErrSignupTicketFull)
	f.clock.t = f.clock.t.Add(2 * time.Hour)
	_, _, err = st.Reserve(ctx, secret, time.Hour)
	require.NoError(t, err, "the lapsed holds no longer count")

	// A total cap counts every signup.
	secret2, _, err := st.Mint(ctx, auth.SignupMint{Group: "blog", Topics: []string{"a"}, MaxTotal: 1})
	require.NoError(t, err)
	_, _, err = st.Reserve(ctx, secret2, time.Minute)
	require.NoError(t, err)
	f.clock.t = f.clock.t.Add(time.Hour)
	_, _, err = st.Reserve(ctx, secret2, time.Minute)
	assert.ErrorIs(t, err, auth.ErrSignupTicketFull)
}

func TestSignupTicket_RefusesUnknownExpiredRevoked(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	st := f.signupTickets()

	_, _, err := st.Reserve(ctx, "nope", time.Minute)
	assert.ErrorIs(t, err, auth.ErrInvalidTicket)

	secret, _, err := st.Mint(ctx, auth.SignupMint{Group: "g", Topics: []string{"a"}, TTL: time.Hour})
	require.NoError(t, err)
	f.clock.t = f.clock.t.Add(2 * time.Hour)
	_, _, err = st.Reserve(ctx, secret, time.Minute)
	assert.ErrorIs(t, err, auth.ErrInvalidTicket, "expired")

	secret, tk, err := st.Mint(ctx, auth.SignupMint{Group: "g", Topics: []string{"a"}})
	require.NoError(t, err)
	require.NoError(t, st.Revoke(ctx, tk.ID))
	_, _, err = st.Reserve(ctx, secret, time.Minute)
	assert.ErrorIs(t, err, auth.ErrInvalidTicket, "revoked")
	assert.ErrorIs(t, st.Revoke(ctx, "missing"), storage.ErrNotFound)

	_, _, err = st.Mint(ctx, auth.SignupMint{Group: "g"})
	assert.Error(t, err, "a ticket names topics")
	_, _, err = st.Mint(ctx, auth.SignupMint{Group: "g", Topics: []string{"a"}, Approval: "maybe"})
	assert.Error(t, err)
}

func TestSignupTicket_ListOmitsSecretsAndShowsCounts(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	st := f.signupTickets()
	secret, tk, err := st.Mint(ctx, auth.SignupMint{Group: "g", Topics: []string{"a"}})
	require.NoError(t, err)
	_, _, err = st.Reserve(ctx, secret, time.Hour)
	require.NoError(t, err)
	list, err := st.List(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, tk.ID, list[0].ID)
	assert.Equal(t, 1, list[0].Pending)
}
