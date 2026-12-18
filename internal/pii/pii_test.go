package pii_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/pii"
)

const line = "mail sam.rivera@acme.com, call +1 415 555 0134 or +442079460958, host 203.0.113.7 / 2001:db8::1."

func TestSpansFindEveryCategory(t *testing.T) {
	var got []string
	for _, s := range pii.Spans(line) {
		got = append(got, s.Category+"="+line[s.Start:s.End])
	}
	assert.Equal(t, []string{
		"email=sam.rivera@acme.com",
		"phone=+1 415 555 0134",
		"phone=+442079460958",
		"ip=203.0.113.7",
		"ip=2001:db8::1",
	}, got)
}

func TestSpansOfPlainTextAreNone(t *testing.T) {
	assert.Empty(t, pii.Spans("kickoff at noon, room 4, version 1.2"))
	assert.Empty(t, pii.Spans(""))
}

func TestMaskCategoryStyle(t *testing.T) {
	got, values := pii.Mask(line, []string{pii.Email, pii.Phone, pii.IP}, false)
	assert.Equal(t, "mail [email], call [phone] or [phone], host [ip] / [ip].", got)
	assert.Equal(t, []pii.Value{
		{Category: pii.Email, Text: "sam.rivera@acme.com"},
		{Category: pii.Phone, Text: "+1 415 555 0134"},
		{Category: pii.Phone, Text: "+442079460958"},
		{Category: pii.IP, Text: "203.0.113.7"},
		{Category: pii.IP, Text: "2001:db8::1"},
	}, values)
}

func TestMaskKeepsCategoriesNotMasked(t *testing.T) {
	got, values := pii.Mask(line, []string{pii.Phone}, false)
	assert.Equal(t, "mail sam.rivera@acme.com, call [phone] or [phone], host 203.0.113.7 / 2001:db8::1.", got)
	assert.Len(t, values, 2)
	same, none := pii.Mask(line, nil, false)
	assert.Equal(t, line, same)
	assert.Empty(t, none)
}

func TestMaskPartialStyle(t *testing.T) {
	got, _ := pii.Mask(line, []string{pii.Email, pii.Phone, pii.IP}, true)
	// Only an email has a partial form; phone and ip show as the
	// category.
	assert.Equal(t, "mail s…@acme.com, call [phone] or [phone], host [ip] / [ip].", got)
}

func TestSplitReplacesEverySpanAndKeepsTheValues(t *testing.T) {
	masked, values := pii.Split(line)
	assert.Equal(t, "mail [email], call [phone] or [phone], host [ip] / [ip].", masked)
	assert.Equal(t, map[string][]string{
		pii.Email: {"sam.rivera@acme.com"},
		pii.Phone: {"+1 415 555 0134", "+442079460958"},
		pii.IP:    {"203.0.113.7", "2001:db8::1"},
	}, values)

	plain, none := pii.Split("nothing here")
	assert.Equal(t, "nothing here", plain)
	assert.Empty(t, none)
}

func TestCategoryValidation(t *testing.T) {
	for _, c := range pii.Categories {
		require.NoError(t, pii.CheckCategory(c))
	}
	err := pii.CheckCategory("address")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "address")
	assert.Contains(t, err.Error(), "no reliable")
	err = pii.CheckCategory("ssn")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "email, ip, phone")
}

func TestToken(t *testing.T) {
	assert.Equal(t, "[email]", pii.Token(pii.Email))
	assert.Equal(t, "[ip]", pii.Token(pii.IP))
}
