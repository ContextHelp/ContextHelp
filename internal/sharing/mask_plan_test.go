package sharing_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/pii"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
)

// maskingPolicy shows every field of notes and masks mask, revealing
// reveal, in style.
func maskingPolicy(name, style string, mask, reveal []string) sharing.Policy {
	return sharing.Policy{
		Name: name, Version: 1, Data: "type==note",
		Fields: map[string][]string{"*": {sharing.FieldAll}},
		Redact: sharing.Redact{Mask: mask, Reveal: reveal, Style: style},
	}
}

// compileMasking compiles a viewer over grants, one per policy, with
// ids g0, g1, ... in policy order, and key as its key policy.
func compileMasking(t *testing.T, key *sharing.Policy, policies ...sharing.Policy) sharing.Viewer {
	t.Helper()
	grants := make([]sharing.Grant, len(policies))
	for i, p := range policies {
		grants[i] = sharing.Grant{ID: "g" + string(rune('0'+i)), Policy: p}
	}
	v, err := sharing.Compile(sharing.Input{PrincipalID: "prn_mask", Grants: grants, KeyPolicy: key})
	require.NoError(t, err)
	return v
}

// An object two grants cover, one masking email and phone and one
// masking nothing, shows unmasked: a category stays masked only if
// every covering grant masks it. A third grant that does not cover the
// object adds nothing.
func TestObjectPlanMasksOnlyWhatEveryCoveringGrantMasks(t *testing.T) {
	v := compileMasking(t, nil,
		maskingPolicy("masks", sharing.RedactCategory, []string{"email", "phone"}, nil),
		maskingPolicy("open", "", nil, nil),
		maskingPolicy("masks-ip", sharing.RedactCategory, []string{"ip"}, nil),
	)
	plan := v.ObjectPlan([]bool{true, true, false})
	assert.Empty(t, plan.Masked, "one covering grant masks nothing: the object shows unmasked")
	assert.False(t, plan.MaskPartial)
	assert.Empty(t, v.Plan().Masked, "over every grant, no category is masked by all")

	only := v.ObjectPlan([]bool{true, false, false})
	assert.Equal(t, []string{"email", "phone"}, only.Masked, "the masking grant alone masks its categories")
}

// Partial style holds only when every policy masking here asks for it:
// a covering grant in the category style wins over one in the partial
// style.
func TestObjectPlanCategoryStyleWinsOverPartial(t *testing.T) {
	v := compileMasking(t, nil,
		maskingPolicy("partial", sharing.RedactPartial, []string{"email"}, nil),
		maskingPolicy("category", sharing.RedactCategory, []string{"email", "phone"}, nil),
		maskingPolicy("other", sharing.RedactCategory, []string{"ip"}, nil),
	)
	both := v.ObjectPlan([]bool{true, true, false})
	assert.Equal(t, []string{"email"}, both.Masked)
	assert.False(t, both.MaskPartial, "a covering grant in the category style wins")

	partial := v.ObjectPlan([]bool{true, false, false})
	assert.Equal(t, []string{"email"}, partial.Masked)
	assert.True(t, partial.MaskPartial, "the partial grant alone shows the partial style")
}

// A key policy that masks a category masks it whatever the grants say:
// it narrows every object's plan and the search mask.
func TestKeyPolicyMasksWhileGrantsDoNot(t *testing.T) {
	key := maskingPolicy("key", sharing.RedactCategory, []string{"ip"}, nil)
	v := compileMasking(t, &key,
		maskingPolicy("open", "", nil, nil),
		maskingPolicy("masks-email", sharing.RedactCategory, []string{"email"}, nil),
	)
	assert.Equal(t, []string{"ip"}, v.Plan().Masked)
	assert.Equal(t, []string{"ip"}, v.ObjectPlan([]bool{true, false}).Masked, "the key policy masks an object the open grant covers")
	assert.Equal(t, []string{"email", "ip"}, v.ObjectPlan([]bool{false, true}).Masked)
	assert.Equal(t, []string{"email", "ip"}, v.Plan().SearchMasked)
	assert.NotContains(t, v.SearchablePII(), "ip")
}

// A grant that reveals a category another grant masks: an object both
// cover shows it, but search masks the union, so the value stays no
// search term anywhere in the viewer's view.
func TestRevealOnOneGrantMaskOnAnotherSearchMasksTheUnion(t *testing.T) {
	v := compileMasking(t, nil,
		maskingPolicy("reveals", sharing.RedactCategory, []string{"email", "phone"}, []string{"email"}),
		maskingPolicy("masks", sharing.RedactCategory, []string{"email"}, nil),
	)
	assert.Empty(t, v.Plan().Masked, "no category is masked by both grants")
	assert.Empty(t, v.ObjectPlan([]bool{true, true}).Masked, "both cover: the revealing grant shows the email, the other the phone")
	assert.Equal(t, []string{"phone"}, v.ObjectPlan([]bool{true, false}).Masked)
	assert.Equal(t, []string{"email"}, v.ObjectPlan([]bool{false, true}).Masked)
	assert.Equal(t, []string{"email", "phone"}, v.Plan().SearchMasked, "search masks every category any grant masks")
	assert.Equal(t, []string{"ip"}, v.SearchablePII())
}

// An object no grant covers masks every category (fail closed).
func TestObjectPlanWithoutCoveringGrantMasksEverything(t *testing.T) {
	v := compileMasking(t, nil,
		maskingPolicy("open", "", nil, nil),
		maskingPolicy("masks-email", sharing.RedactPartial, []string{"email"}, nil),
	)
	for name, covering := range map[string][]bool{"none": nil, "all false": {false, false}} {
		t.Run(name, func(t *testing.T) {
			plan := v.ObjectPlan(covering)
			assert.Equal(t, pii.Categories, plan.Masked)
			assert.False(t, plan.MaskPartial, "no masking policy asked for the partial style")
		})
	}
}
